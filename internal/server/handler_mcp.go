package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpSessionKey struct{}

type mcpPage struct {
	Page *int `json:"page,omitempty" jsonschema:"页码从 1 开始，默认第 1 页"`
}

type mcpSearch struct {
	mcpPage
	Query string `json:"query" jsonschema:"搜索关键词"`
}

type mcpBook struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
}

type mcpCatalog struct {
	Books    []mcpBook `json:"books"`
	NextPage *int      `json:"next_page"`
}

func (s *Server) registerMCP(mux *http.ServeMux) {
	server := mcp.NewServer(&mcp.Implementation{Name: "WackyBooks", Version: appVersion}, nil)
	tool := func(name, description string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}
	}
	mcp.AddTool(server, tool("list_books", "分页浏览当前用户有权访问的电子书。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in mcpPage) (*mcp.CallToolResult, mcpCatalog, error) {
			return s.mcpBooks(ctx, in, catalogFilter{})
		})
	mcp.AddTool(server, tool("list_favorites", "分页查看当前用户收藏的电子书。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in mcpPage) (*mcp.CallToolResult, mcpCatalog, error) {
			return s.mcpBooks(ctx, in, catalogFilter{favorites: true})
		})
	mcp.AddTool(server, tool("search_books", "按关键词检索当前用户可见的书目。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in mcpSearch) (*mcp.CallToolResult, mcpCatalog, error) {
			var filter catalogFilter
			q := strings.TrimSpace(in.Query)
			if q == "" {
				return nil, mcpCatalog{}, errors.New("请输入搜索关键词")
			}
			if !filter.setSearch(q) {
				return nil, mcpCatalog{}, errors.New("搜索关键词过长")
			}
			return s.mcpBooks(ctx, in.mcpPage, filter)
		})

	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 64 << 10,
			// A same-host reverse proxy keeps the public Host on a loopback connection.
			// Require a device key and check browser origins before reaching the SDK.
			DisableLocalhostProtection: true,
		})
	handler := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		session, err := s.opdsKeyLogin(r, mcpDeviceKey(r))
		if err != nil {
			slog.Error("mcp_authenticate", "cause", errorKind(err))
			http.Error(w, "Authentication unavailable", http.StatusServiceUnavailable)
			return
		}
		if session.Source == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="WackyBooks"`)
			http.Error(w, "Device key required", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), mcpSessionKey{}, session)
		transport.ServeHTTP(w, r.WithContext(ctx))
	}))
	mux.Handle("/mcp", handler)
}

func mcpDeviceKey(r *http.Request) string {
	scheme, key, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return key
}

func (s *Server) mcpBooks(ctx context.Context, in mcpPage, filter catalogFilter) (*mcp.CallToolResult, mcpCatalog, error) {
	page := 1
	if in.Page != nil {
		page = *in.Page
	}
	if page < 1 || page > maxCatalogPage {
		return nil, mcpCatalog{}, errors.New("页码超出范围")
	}
	session, ok := ctx.Value(mcpSessionKey{}).(Session)
	if !ok {
		return nil, mcpCatalog{}, errors.New("缺少设备密钥")
	}
	s.mu.Lock()
	size := s.state.pageSize()
	s.mu.Unlock()
	books, more, err := s.catalogBooks(ctx, session, filter, size, (page-1)*size)
	if err != nil {
		slog.Error("mcp_query", "cause", errorKind(err))
		return nil, mcpCatalog{}, errors.New("暂时无法读取书目")
	}
	result := mcpCatalog{Books: make([]mcpBook, 0, len(books))}
	for _, b := range books {
		result.Books = append(result.Books, mcpBook{
			ID:    "urn:wackybooks:book:" + strconv.FormatInt(b.ID, 10),
			Title: b.displayTitle(), Authors: append([]string{}, b.Authors...),
		})
	}
	if more {
		next := page + 1
		result.NextPage = &next
	}
	return nil, result, nil
}
