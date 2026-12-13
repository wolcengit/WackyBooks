package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Match complete placeholders only. Initials, imprints and series codes may be real names.
func placeholderName(kind, value string) bool {
	n := strings.TrimSpace(value)
	if n == "" || n == unknownGroup[kind] {
		return false
	}
	n = strings.ToLower(strings.TrimSpace(norm.NFKC.String(n)))
	switch n {
	case "txd", "n/a", "n.a.", "null", "undefined", "unknown", "未填写", "未填", "不详", "不詳", "未知", "暂无", "暫無", "无数据", "無資料", "暂无信息", "未知信息", "[unknown]", "(unknown)":
		return true
	}
	if strings.Trim(n, " ?-_.…/\\*#~—–") == "" {
		return true
	}
	switch kind {
	case "authors":
		return n == "unknown author" || n == "作者不详" || n == "作者不詳" || n == "作者未知"
	case "publishers":
		return n == "unknown publisher" || n == "出版者不详" || n == "出版社不详" || n == "出版社未知"
	case "series":
		return n == "unknown series" || n == "系列不详" || n == "系列未知" || n == "无系列"
	}
	return false
}

func cleanMetadata[K comparable](tx *sql.Tx, books map[K]Book) error {
	return planCleanup(context.Background(), tx, books, func(updates map[int64]groupUpdate, change groupChange) error {
		return writeGroupRename(context.Background(), tx, updates, change)
	})
}

// Scans can prepare corrections in a read transaction and save their history at publication.
func planCleanup[K comparable](ctx context.Context, tx *sql.Tx, books map[K]Book, save func(map[int64]groupUpdate, groupChange) error) error {
	type work struct {
		library int64
		path    string
	}
	type batch struct {
		names   map[string]string
		updates map[int64]groupUpdate
		works   map[work]bool
	}
	keys := make([]K, 0, 256)
	ids := make([]int64, 0, 256)
	flush := func() error {
		if len(ids) == 0 {
			return nil
		}
		raw, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT i.book_id,c.kind,i.before_value FROM metadata_change_items i
 JOIN metadata_changes c ON c.id=i.change_id WHERE i.book_id IN (SELECT value FROM json_each(?))
 AND c.origin='cleanup' AND c.undone!=0`, string(raw))
		if err != nil {
			return err
		}
		defer rows.Close()
		type field struct {
			id          int64
			kind, value string
		}
		restored := map[field]bool{}
		for rows.Next() {
			var f field
			if err := rows.Scan(&f.id, &f.kind, &f.value); err != nil {
				return err
			}
			restored[f] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		batches := map[string]*batch{}
		for _, key := range keys {
			book := books[key]
			classify := func(kind string, values ...string) {
				var names map[string]string
				for _, value := range values {
					if placeholderName(kind, value) {
						if names == nil {
							names = map[string]string{}
						}
						names[strings.TrimSpace(value)] = unknownGroup[kind]
					}
				}
				if len(names) == 0 || restored[field{book.ID, kind, fieldValue(book, kind)}] {
					return
				}
				b := batches[kind]
				if b == nil {
					b = &batch{map[string]string{}, map[int64]groupUpdate{}, map[work]bool{}}
					batches[kind] = b
				}
				for source, target := range names {
					b.names[source] = target
				}
				before := book
				sources := book.renameMetadata(kind, names)
				b.updates[book.ID] = groupUpdate{before, book, sources}
				b.works[work{book.Library, workPath(book)}] = true
			}
			classify("publishers", book.Publisher)
			classify("authors", book.Authors...)
			classify("series", book.Series)
			books[key] = book
		}
		// Match the order in which each edition's snapshots above were built.
		for _, kind := range []string{"publishers", "authors", "series"} {
			if b := batches[kind]; b != nil {
				change := groupChange{Kind: kind, Actor: "系统", Cleanup: true, Names: b.names, Count: len(b.works)}
				if err := save(b.updates, change); err != nil {
					return err
				}
			}
		}
		keys, ids = keys[:0], ids[:0]
		return nil
	}
	for key, book := range books {
		if err := ctx.Err(); err != nil {
			return err
		}
		match := placeholderName("publishers", book.Publisher) || placeholderName("series", book.Series)
		for _, name := range book.Authors {
			if match || placeholderName("authors", name) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		keys = append(keys, key)
		ids = append(ids, book.ID)
		if len(keys) == cap(keys) {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
