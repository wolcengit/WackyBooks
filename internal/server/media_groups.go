package server

import (
	"cmp"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rwcarlsen/goexif/exif"
)

// Keep location processing offline. A sidecar can supply a named region.
func (b *Book) loadPhoto(root *os.Root) {
	f, err := root.Open(b.Path)
	if err != nil {
		return
	}
	defer f.Close()
	x, err := exif.Decode(io.LimitReader(f, 2<<20))
	if err != nil {
		return
	}
	if date, err := x.DateTime(); err == nil {
		b.Date = date.Format(time.DateOnly)
	}
	if model, err := x.Get(exif.Model); err == nil {
		name, _ := model.StringVal()
		b.Device = strings.TrimSpace(name)
	}
	if lat, lon, err := x.LatLong(); err == nil && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
		b.Region = fmt.Sprintf("%.1f°, %.1f°", lat, lon)
	}
}

type mediaGroup struct {
	Key, Name string
	Library   int64
	Count     int
	Cover     int64
}

func (b Book) mediaGroup(tab string) mediaGroup {
	var name string
	switch tab {
	case "folder":
		dir := path.Dir(b.Path)
		return mediaGroup{Key: strconv.FormatInt(b.Library, 10) + "/" + dir, Name: dir, Library: b.Library}
	case "time":
		name = b.Added.Format("2006-01")
		if len(b.Date) >= 7 {
			if month, err := time.Parse("2006-01", b.Date[:7]); err == nil {
				name = month.Format("2006-01")
			}
		}
	case "region":
		name = cmp.Or(strings.TrimSpace(b.Region), "未知地区")
	case "device":
		name = cmp.Or(strings.TrimSpace(b.Device), "未知设备")
	}
	return mediaGroup{Key: name, Name: name}
}

// Count across the entire filtered result, then paginate groups or their contents.
func (s *Server) groupedMedia(r *http.Request, session Session, query string, args []any, offset int64, size int, extra map[string]any) ([]shelfBook, bool, error) {
	params := r.URL.Query()
	tab, key := params.Get("tab"), params.Get("group")
	items := []shelfBook{}
	groups := []mediaGroup{}
	positions := map[string]int{}
	var total int64
	err := readRowsContext(r.Context(), s.db, query, func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		b, ok := s.accessibleBook(session, id)
		if !ok {
			return nil
		}
		g := b.mediaGroup(tab)
		if key != "" {
			if g.Key == key {
				total++
				if total > offset && len(items) < size {
					items = append(items, compactBook(b))
				}
			}
			return nil
		}
		i, found := positions[g.Key]
		if !found {
			i = len(groups)
			positions[g.Key] = i
			g.Cover = id
			groups = append(groups, g)
		}
		groups[i].Count++
		return nil
	}, args...)
	if key != "" || err != nil {
		extra["mediaTotal"] = total
		return items, offset+int64(size) < total, err
	}
	slices.SortFunc(groups, func(a, b mediaGroup) int {
		if tab == "time" {
			return cmp.Compare(b.Name, a.Name)
		}
		return cmp.Or(cmp.Compare(a.Library, b.Library), cmp.Compare(a.Name, b.Name))
	})
	start := min(int64(len(groups)), offset)
	end := min(int64(len(groups)), start+int64(size))
	extra["mediaTotal"] = len(groups)
	extra["mediaGroups"] = groups[start:end]
	return items, end < int64(len(groups)), nil
}
