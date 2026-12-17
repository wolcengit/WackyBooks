package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"
)

const availabilityTask = "书库可用性检查"

func (s *Server) checkAvailability(libraryID int64, stats *scanStats, progress func(library, name string)) error {
	ctx := stats.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// Keep library configuration and metadata stable until the checked index is published.
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	s.mu.Lock()
	i := slices.IndexFunc(s.state.Libraries, func(lib Library) bool { return lib.ID == libraryID })
	if i < 0 {
		s.mu.Unlock()
		return errLibraryNotFound
	}
	lib := s.state.Libraries[i]
	dirs := s.directories[libraryID]
	snapshot := Server{books: make(map[int64]Book)}
	for id, b := range s.books {
		if b.Library == libraryID {
			snapshot.books[id] = b
		}
	}
	s.mu.Unlock()

	root, err := os.OpenRoot(lib.Directory)
	if err != nil {
		return errLibraryUnavailable
	}
	defer root.Close()
	original, err := root.Stat(".")
	if err != nil {
		return errLibraryUnavailable
	}
	audio, err := s.startAudioScan(ctx, lib, root)
	if err != nil {
		return err
	}

	stats.fileTotal = len(snapshot.books) + len(dirs) + len(audio.remaining)
	stats.filesCounted = true
	if progress != nil {
		progress(lib.Name, "")
	}
	available := func(name string, directory bool) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		stats.fileIndex++
		if progress != nil {
			progress(lib.Name, name)
		}
		dir := name
		if !directory {
			dir, _ = path.Split(name)
		}
		if ignoredLibraryDir(dir) {
			return false, nil
		}
		info, err := root.Stat(filepath.FromSlash(name))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("无法检查 %s：%w", name, err)
		}
		if directory {
			return info.IsDir(), nil
		}
		return info.Mode().IsRegular(), nil
	}

	plan := &scanIndex{}
	for id, b := range snapshot.books {
		ok, err := available(b.Path, false)
		if err != nil {
			return err
		}
		if !ok {
			plan.removed = append(plan.removed, id)
			delete(snapshot.books, id)
		}
	}
	for _, dir := range dirs {
		ok, err := available(dir, true)
		if err != nil {
			return err
		}
		if ok {
			plan.directories = append(plan.directories, dir)
		}
	}
	for path := range audio.remaining {
		name := path
		if source := audio.sources[path]; source != "" {
			name = source
		}
		ok, err := available(name, false)
		if err != nil {
			return err
		}
		if ok {
			delete(audio.remaining, path)
		}
	}
	if len(plan.removed) > 0 {
		snapshot.rebuildHome(0)
		plan.home = snapshot.home[libraryID]
	}
	err = s.commitScan(ctx, plan, nil, libraryID, audio, func() error {
		current, err := os.Stat(lib.Directory)
		if err != nil || !os.SameFile(original, current) {
			return errLibraryUnavailable
		}
		if stats.beforeCommit != nil {
			return stats.beforeCommit()
		}
		return ctx.Err()
	})
	if err == nil {
		stats.removedBooks = len(plan.removed)
		stats.removedDirectories = len(dirs) - len(plan.directories)
		stats.removedTracks = len(audio.remaining)
	}
	return err
}
