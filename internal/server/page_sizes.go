package server

import "net/http"

const maxPageSize = 100

// BooksPerPage remains in its original column for existing installations.
type pageSizes struct {
	Home, Groups, Search, CSV                  int
	AudioHome, Audio, Video                    int
	Libraries, LibraryGroups, AI, Users, Tasks int
}

type displaySettings struct {
	BooksPerPage int
	pageSizes
}

func defaultDisplaySettings() displaySettings {
	return displaySettings{BooksPerPage: 10, pageSizes: pageSizes{
		Home: 10, Groups: 24, Search: 48, CSV: 50,
		AudioHome: 12, Audio: 50, Video: 24,
		Libraries: 10, LibraryGroups: 25, AI: 25, Users: 25, Tasks: 25,
	}}
}

func (p displaySettings) valid() bool {
	for _, n := range []int{p.BooksPerPage, p.Home, p.Groups, p.Search, p.CSV, p.AudioHome, p.Audio,
		p.Video, p.Libraries, p.LibraryGroups, p.AI, p.Users, p.Tasks} {
		if n < 1 || n > maxPageSize {
			return false
		}
	}
	return true
}

func (s State) displaySettings() displaySettings {
	p := displaySettings{s.pageSize(), s.PageSizes}
	if p.pageSizes == (pageSizes{}) {
		p.pageSizes = defaultDisplaySettings().pageSizes
	}
	return p
}

func (s *Server) systemSettings(w http.ResponseWriter, r *http.Request) {
	settings := s.state.displaySettings()
	previousTasks := settings.Tasks
	if r.Method == http.MethodGet {
		reply(w, map[string]any{"current": settings, "defaults": defaultDisplaySettings()})
		return
	}
	// Older clients submit only BooksPerPage. Keep the other saved values.
	settings.BooksPerPage = 0
	if !decode(w, r, &settings) {
		return
	}
	if !settings.valid() {
		fail(w, http.StatusBadRequest, "显示数量必须是 1 到 100 之间的整数")
		return
	}
	if s.update(w, func(next *State) error {
		next.BooksPerPage = settings.BooksPerPage
		next.PageSizes = settings.pageSizes
		return nil
	}) {
		if previousTasks != settings.Tasks {
			s.taskMu.Lock()
			s.taskRevision++
			s.taskMu.Unlock()
		}
		reply(w, settings)
	}
}
