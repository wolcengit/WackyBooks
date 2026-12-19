package server

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

func deviceLabel(agent string) string {
	switch {
	case strings.Contains(agent, "Android") && strings.Contains(agent, "; wv"):
		return "Android 安装版"
	case strings.Contains(agent, "Android"):
		return "Android"
	case strings.Contains(agent, "iPhone"), strings.Contains(agent, "iPad"):
		return "iOS 浏览器"
	case strings.Contains(agent, "Windows"):
		return "Windows 浏览器"
	case strings.Contains(agent, "Macintosh"):
		return "macOS 浏览器"
	case strings.Contains(agent, "Linux"):
		return "Linux 浏览器"
	default:
		return "其他客户端"
	}
}

// Revocation handles are separate from cookie values and scoped to the owner.
func (s *Server) devices(w http.ResponseWriter, r *http.Request, owner Session, current string) {
	var in struct{ ID string }
	if r.Method == "POST" && !decode(w, r, &in) {
		return
	}
	type device struct {
		ID, Name string
		Last     time.Time
		Current  bool
	}
	out := []device{}
	for key, item := range s.sessions {
		if item.readerID != owner.readerID || !time.Now().Before(item.Expires) {
			continue
		}
		id := digestKey("device:" + key)
		if r.Method == "POST" && key != current && id == in.ID {
			delete(s.sessions, key)
			continue
		}
		out = append(out, device{id, item.device, item.seen, key == current})
	}
	slices.SortFunc(out, func(a, b device) int { return b.Last.Compare(a.Last) })
	reply(w, out)
}
