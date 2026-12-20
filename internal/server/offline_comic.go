package server

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

const (
	comicMIME       = "application/vnd.comicbook+zip"
	comicLimit      = 96 << 20
	comicImageLimit = 24 << 20
	comicEntryLimit = 3000
)

var errComic = errors.New("invalid or unsupported comic archive")

type comicPage struct {
	name string
	size int64
	crc  uint32
	data []byte
	ext  string
}

func comicImageName(name string) bool {
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), ".") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp":
		return true
	}
	return false
}

func comicImage(p *comicPage, r io.Reader) error {
	if p.size <= 0 || p.size > comicImageLimit {
		return errComic
	}
	p.data = make([]byte, p.size)
	if _, err := io.ReadFull(r, p.data); err != nil {
		return err
	}
	kind := detectImage(p.data)
	switch kind {
	case "image/jpeg":
		p.ext = ".jpg"
	case "image/png", "image/gif", "image/bmp", "image/webp":
		p.ext = "." + strings.TrimPrefix(kind, "image/")
	default:
		return errComic
	}
	if !fitsImage(bytes.NewReader(p.data), kind, 25_000_000) {
		return errComic
	}
	return nil
}

func comicLookup() (string, error) {
	for _, tool := range []string{"7zz", "7z"} {
		if bin, err := exec.LookPath(tool); err == nil {
			return bin, nil
		}
	}
	return "", errCHMTool
}

func comicCommand(ctx context.Context, f *os.File, args ...string) (*exec.Cmd, error) {
	bin, err := comicLookup()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, append(args, "--", "/proc/self/fd/3")...)
	cmd.ExtraFiles = []*os.File{f}
	return cmd, nil
}

func comicArchivePages(ctx context.Context, f *os.File, kind string) ([]comicPage, error) {
	list, err := comicCommand(ctx, f, "l", "-slt", "-ba", "-sccUTF-8", "-t"+kind)
	if err != nil {
		return nil, err
	}
	out, err := list.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := list.Start(); err != nil {
		return nil, err
	}
	limited := &io.LimitedReader{R: out, N: 4 << 20}
	pages, parseErr := comicArchiveList(limited)
	if limited.N == 0 {
		parseErr = errComic
	}
	if parseErr != nil {
		_ = list.Process.Kill()
	}
	if err := list.Wait(); err != nil && parseErr == nil {
		return nil, err
	}
	if parseErr != nil {
		return nil, parseErr
	}
	include, err := os.CreateTemp("", "wacky-comic-entries-*")
	if err != nil {
		return nil, err
	}
	defer include.Close()
	defer os.Remove(include.Name())
	for _, p := range pages {
		if _, err := fmt.Fprintln(include, p.name); err != nil {
			return nil, err
		}
	}
	if _, err := include.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	// Extract only into stdout. Member paths never become filesystem paths.
	extract, err := comicCommand(ctx, f, "x", "-so", "-spd", "-ssc", "-sccUTF-8",
		"-scsUTF-8", "-mmt=1", "-mmemuse=128m", "-t"+kind, "-i@/proc/self/fd/4")
	if err != nil {
		return nil, err
	}
	extract.ExtraFiles = append(extract.ExtraFiles, include)
	stream, err := extract.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := extract.Start(); err != nil {
		return nil, err
	}
	var readErr error
	for i := range pages {
		p := &pages[i]
		if readErr = comicImage(p, stream); readErr != nil {
			break
		}
		if crc32.ChecksumIEEE(p.data) != p.crc {
			readErr = errComic
			break
		}
	}
	if readErr == nil {
		var extra [1]byte
		if n, err := stream.Read(extra[:]); n != 0 || err != io.EOF {
			readErr = errComic
		}
	}
	if readErr != nil {
		_ = extract.Process.Kill()
	}
	err = extract.Wait()
	if readErr != nil {
		return nil, readErr
	}
	return pages, err
}

func comicArchiveList(input io.Reader) ([]comicPage, error) {
	scanner := bufio.NewScanner(input)
	var pages []comicPage
	fields := make(map[string]string)
	var size int64
	seen := make(map[string]bool)
	add := func() error {
		name := fields["Path"]
		if !comicImageName(name) || fields["Folder"] == "+" || strings.HasPrefix(fields["Attributes"], "D") {
			return nil
		}
		n, err := strconv.ParseInt(fields["Size"], 10, 64)
		crc, crcErr := strconv.ParseUint(fields["CRC"], 16, 32)
		if err != nil || crcErr != nil || strings.ContainsAny(name, "\r\n\x00") || len(name) > 2048 ||
			fields["Encrypted"] != "-" || n <= 0 || n > comicImageLimit || n > comicLimit-size ||
			len(pages) >= comicEntryLimit || seen[name] {
			return errComic
		}
		seen[name] = true
		size += n
		pages = append(pages, comicPage{name: name, size: n, crc: uint32(crc)})
		return nil
	}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if err := add(); err != nil {
				return nil, err
			}
			clear(fields)
		} else if k, v, ok := strings.Cut(line, " = "); ok {
			fields[k] = v
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if err := add(); err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, errComic
	}
	return pages, nil
}

func comicTarPages(ctx context.Context, src io.Reader) ([]comicPage, error) {
	input := &io.LimitedReader{R: src, N: comicLimit + 8<<20}
	t := tar.NewReader(input)
	var pages []comicPage
	var size int64
	for i := 0; i < 10000; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := t.Next()
		if err == io.EOF && input.N > 0 {
			if len(pages) == 0 {
				return nil, errComic
			}
			return pages, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !comicImageName(h.Name) {
			continue
		}
		if h.Size <= 0 || h.Size > comicLimit-size || len(pages) >= comicEntryLimit {
			return nil, errComic
		}
		p := comicPage{name: h.Name, size: h.Size}
		if err := comicImage(&p, t); err != nil {
			return nil, err
		}
		size += h.Size
		pages = append(pages, p)
	}
	return nil, errComic
}

func readComicPages(ctx context.Context, f *os.File, format string) ([]comicPage, error) {
	header, err := previewHeader(f)
	if err != nil {
		return nil, err
	}
	switch format {
	case "cb7":
		return comicArchivePages(ctx, f, "7z")
	case "cbr":
		kind := "Rar"
		if bytes.HasPrefix(header, []byte("Rar!\x1a\x07\x01\x00")) {
			kind = "Rar5"
		}
		return comicArchivePages(ctx, f, kind)
	case "cbt":
		if bytes.HasPrefix(header, []byte{0x1f, 0x8b}) {
			r, err := gzip.NewReader(f)
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return comicTarPages(ctx, r)
		}
		if bytes.HasPrefix(header, []byte("BZh")) {
			return comicTarPages(ctx, bzip2.NewReader(f))
		}
		if bytes.HasPrefix(header, []byte{0xfd, '7', 'z', 'X', 'Z', 0}) {
			cmd, err := comicCommand(ctx, f, "x", "-so", "-mmt=1", "-txz")
			if err != nil {
				return nil, err
			}
			p, err := cmd.StdoutPipe()
			if err != nil {
				return nil, err
			}
			if err = cmd.Start(); err != nil {
				return nil, err
			}
			pages, readErr := comicTarPages(ctx, p)
			if readErr == nil {
				// Permit normal TAR padding, while bounding bytes beyond the end marker.
				n, err := io.Copy(io.Discard, io.LimitReader(p, 1<<20))
				if err != nil || n >= 1<<20 {
					readErr = errComic
				}
			}
			if readErr != nil {
				_ = cmd.Process.Kill()
			}
			err = cmd.Wait()
			if readErr != nil {
				return nil, readErr
			}
			return pages, err
		}
		return comicTarPages(ctx, f)
	}
	return nil, errComic
}

func writeComicZip(w io.Writer, pages []comicPage) error {
	order := collate.New(language.Und, collate.Numeric)
	slices.SortStableFunc(pages, func(a, b comicPage) int { return order.CompareString(a.name, b.name) })
	zipper := zip.NewWriter(w)
	for i, p := range pages {
		out, err := zipper.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%05d%s", i+1, p.ext), Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err = out.Write(p.data); err != nil {
			return err
		}
	}
	return zipper.Close()
}

func serveOfflineComic(w http.ResponseWriter, r *http.Request, book Book) {
	identity := func() (string, error) {
		f, err := book.open()
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > comicLimit {
			return "", errComic
		}
		return artifactSource(book, info, "comic-cbz-v1"), nil
	}
	serveGenerated(w, r, book, identity, func(w http.ResponseWriter, r *http.Request, f *os.File) {
		ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
		defer cancel()
		pages, err := readComicPages(ctx, f, book.Format)
		if err != nil {
			logFailure(w, "offline_comic", err)
			code := http.StatusUnprocessableEntity
			if errors.Is(err, errCHMTool) {
				code = http.StatusServiceUnavailable
			}
			fail(w, code, "无法生成离线漫画，请检查归档格式、解压大小及 7-Zip 安装")
			return
		}
		w.Header().Set("Content-Type", comicMIME)
		if err := writeComicZip(w, pages); err != nil {
			fail(w, http.StatusInsufficientStorage, "无法保存离线漫画")
		}
	})
}
