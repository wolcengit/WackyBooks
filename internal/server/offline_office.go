package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	officeSourceLimit = 48 << 20
	officePDFLimit    = 64 << 20
)

const officeProfile = `<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry">
 <item oor:path="/org.openoffice.Office.Common/Security/Scripting">
  <prop oor:name="DisableMacrosExecution" oor:op="fuse"><value>true</value></prop>
  <prop oor:name="DisableActiveContent" oor:op="fuse"><value>true</value></prop>
  <prop oor:name="BlockUntrustedRefererLinks" oor:op="fuse"><value>true</value></prop>
 </item>
 <item oor:path="/org.openoffice.Office.Calc/Content/Update">
  <prop oor:name="Link" oor:op="fuse"><value>2</value></prop>
 </item>
</oor:items>`

func officeFormat(format string) bool {
	switch format {
	case "doc", "docx", "rtf", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp":
		return true
	}
	return false
}

// Conversion is opt-in because the host must permit the configured isolation
// helper to run. Never fall back to running LibreOffice without isolation.
func officePreviewCommand() string {
	name := os.Getenv("WACKY_OFFICE_CONVERTER")
	if !filepath.IsAbs(name) {
		return ""
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return bin
}

func generateOfficePDF(ctx context.Context, dst io.Writer, src io.Reader, format, bin string) error {
	if !officeFormat(format) {
		return errors.New("unsupported Office format")
	}
	work, err := os.MkdirTemp("", "wacky-office-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	profile := filepath.Join(work, "profile", "user")
	if err = os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(profile, "registrymodifications.xcu"), []byte(officeProfile), 0600); err != nil {
		return err
	}
	source, err := os.OpenFile(filepath.Join(work, "source."+format), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(source, io.LimitReader(src, officeSourceLimit+1))
	if err = errors.Join(copyErr, source.Close()); err != nil {
		return err
	}
	if n == 0 || n > officeSourceLimit {
		return errors.New("Office source size outside limits")
	}
	cmd := exec.CommandContext(ctx, bin, work, format)
	cmd.WaitDelay = 2 * time.Second
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("Office conversion helper: %w", err)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat("source.pdf")
	if err != nil || !info.Mode().IsRegular() || info.Size() < 10 || info.Size() > officePDFLimit {
		return errors.New("Office helper produced no usable PDF")
	}
	pdf, err := root.Open("source.pdf")
	if err != nil {
		return err
	}
	defer pdf.Close()
	var header [5]byte
	if _, err = pdf.ReadAt(header[:], 0); err != nil || !bytes.Equal(header[:], []byte("%PDF-")) {
		return errors.New("Office helper output is not PDF")
	}
	_, err = io.CopyN(dst, pdf, info.Size())
	return err
}

func serveOfflineOffice(w http.ResponseWriter, r *http.Request, book Book) {
	bin := officePreviewCommand()
	if bin == "" {
		fail(w, http.StatusServiceUnavailable, "服务端尚未启用 Office 排版转换")
		return
	}
	identity := func() (string, error) {
		f, err := book.open()
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > officeSourceLimit {
			return "", errors.New("Office source size outside limits")
		}
		return artifactSource(book, info, "office-pdf-v1", bin), nil
	}
	serveGenerated(w, r, book, identity, func(w http.ResponseWriter, r *http.Request, f *os.File) {
		ctx, cancel := context.WithTimeout(r.Context(), 70*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/pdf")
		if err := generateOfficePDF(ctx, w, f, book.Format, bin); err != nil {
			logFailure(w, "offline_office", err)
			fail(w, http.StatusUnprocessableEntity, "无法生成排版 PDF，请检查文档格式和服务端 Office 转换配置")
		}
	})
}
