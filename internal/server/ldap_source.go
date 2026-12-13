package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

var errLDAPCredentials = errors.New("LDAP 用户名或密码错误")
var errLDAPServiceBind = errors.New("LDAP 服务账号绑定失败（49）：请核对目录中的完整绑定 DN 和绑定密码，尚未执行用户搜索")

type ldapIdentity struct {
	readerID string
	admin    bool
}

func (c LDAPConfig) dial(ctx context.Context) (*ldap.Conn, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	cfg, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}
	hosts := strings.Split(c.Host, ",")
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	var last error
	for i, host := range hosts {
		// Reserve part of the deadline for each remaining host. Fail over
		// only on connection errors, never after sending a password.
		attempt, stop := context.WithTimeout(ctx, c.timeout()/time.Duration(len(hosts)-i))
		conn, err := c.dialHost(attempt, strings.TrimSpace(host), cfg)
		stop()
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("LDAP 连接失败: %w", last)
}

func (c LDAPConfig) dialHost(ctx context.Context, host string, cfg *tls.Config) (*ldap.Conn, error) {
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(c.Port)))
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	raw.SetDeadline(deadline)
	if cfg != nil {
		cfg = cfg.Clone()
		cfg.ServerName = host
	}
	if c.SecurityProtocol == ldapTLS {
		secure := tls.Client(raw, cfg)
		if err := secure.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, fmt.Errorf("LDAPS 握手失败: %w", err)
		}
		raw = secure
	}
	conn := ldap.NewConn(raw, c.SecurityProtocol == ldapTLS)
	conn.Start()
	conn.SetTimeout(c.timeout())
	if c.SecurityProtocol == ldapStartTLS {
		if err := conn.StartTLS(cfg); err != nil {
			conn.Close()
			return nil, fmt.Errorf("StartTLS 失败: %w", err)
		}
	}
	raw.SetDeadline(time.Now().Add(c.timeout()))
	return conn, nil
}

func (c LDAPConfig) bindService(conn *ldap.Conn) error {
	if c.BindDN == "" {
		return nil
	}
	err := conn.Bind(c.BindDN, c.BindPassword)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
		return errLDAPServiceBind
	}
	if err != nil {
		return fmt.Errorf("LDAP 服务账号绑定失败: %w", err)
	}
	return nil
}

func bindLDAPUser(conn *ldap.Conn, dn, password string) error {
	err := conn.Bind(dn, password)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
		return fmt.Errorf("%w：用户绑定失败（49），请核对用户 DN 和密码", errLDAPCredentials)
	}
	if err != nil {
		return fmt.Errorf("LDAP 用户绑定失败: %w", err)
	}
	return nil
}

// Single-user lookups must be unique. Membership tests only need one hit.
func (c LDAPConfig) search(conn *ldap.Conn, base string, scope int, filter string, limit int, attrs ...string) ([]*ldap.Entry, error) {
	if len(attrs) == 0 {
		attrs = []string{"1.1"}
	}
	result, err := conn.Search(ldap.NewSearchRequest(base, scope, ldap.NeverDerefAliases, limit, c.TimeoutSeconds, false, filter, attrs, nil))
	if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
		if limit == 1 && result != nil && len(result.Entries) > 0 {
			return result.Entries, nil
		}
		if limit == 2 {
			return nil, fmt.Errorf("%w：用户过滤器匹配多个条目", errLDAPCredentials)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("LDAP 搜索失败: %w", err)
	}
	return result.Entries, nil
}

func (c LDAPConfig) userEntry(conn *ldap.Conn, base string, scope int, filter string, attrs ...string) (*ldap.Entry, error) {
	entries, err := c.search(conn, base, scope, filter, 2, attrs...)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w：用户过滤器未匹配条目", errLDAPCredentials)
	}
	if len(entries) != 1 || entries[0].DN == "" {
		return nil, fmt.Errorf("%w：无法确定唯一用户 DN", errLDAPCredentials)
	}
	return entries[0], nil
}

func (c LDAPConfig) readIdentity(conn *ldap.Conn, entry *ldap.Entry) (ldapIdentity, error) {
	var id ldapIdentity
	if c.GroupsEnabled {
		uid := entry.DN
		if !strings.EqualFold(c.UserUID, "dn") {
			uid = entry.GetEqualFoldAttributeValue(c.UserUID)
		}
		if uid == "" {
			return id, errors.New("LDAP 无法读取组成员对应的用户属性")
		}
		filter := "(" + c.GroupMemberUID + "=" + ldap.EscapeFilter(uid) + ")"
		if c.GroupFilter != "" {
			filter = "(&" + c.GroupFilter + filter + ")"
		}
		groups, err := c.search(conn, c.GroupDN, ldap.ScopeWholeSubtree, filter, 1)
		if err != nil {
			return id, fmt.Errorf("组成员检查失败: %w", err)
		}
		if len(groups) == 0 {
			return id, fmt.Errorf("%w：不在允许登录的组中", errLDAPCredentials)
		}
	}
	if c.AdminFilter != "" {
		admins, err := c.search(conn, entry.DN, ldap.ScopeBaseObject, c.AdminFilter, 1)
		if err != nil {
			return id, fmt.Errorf("管理员过滤器检查失败: %w", err)
		}
		id.admin = len(admins) > 0
	}
	// Keep the reader key stable across binding modes and directory upgrades.
	raw := []byte("ldap-dn\x00" + entry.DN)
	if !strings.EqualFold(c.IDAttribute, "dn") {
		values := entry.GetEqualFoldRawAttributeValues(c.IDAttribute)
		if len(values) != 1 || len(values[0]) == 0 {
			return id, fmt.Errorf("无法读取唯一标识属性 %s，请检查属性读取权限", c.IDAttribute)
		}
		raw = values[0]
	}
	key := sha256.Sum256(raw)
	id.readerID = hex.EncodeToString(key[:])
	return id, nil
}

func (c LDAPConfig) authenticate(ctx context.Context, name, password string) (ldapIdentity, error) {
	var empty ldapIdentity
	if password == "" || len(password) > 4096 {
		return empty, errLDAPCredentials
	}
	if err := c.checkLoginName(name); err != nil {
		return empty, err
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return empty, err
	}
	defer conn.Close()
	filter, _ := ldapTemplate(c.Filter, name, ldap.EscapeFilter)
	var attrs []string
	if !strings.EqualFold(c.IDAttribute, "dn") {
		attrs = append(attrs, c.IDAttribute)
	}
	if c.GroupsEnabled && !strings.EqualFold(c.UserUID, "dn") && !strings.EqualFold(c.UserUID, c.IDAttribute) {
		attrs = append(attrs, c.UserUID)
	}

	var dn string
	if c.Mode == ldapDirect {
		dn, _ = ldapTemplate(c.UserDN, name, ldap.EscapeDN)
		if err := bindLDAPUser(conn, dn, password); err != nil {
			return empty, err
		}
	} else if err := c.bindService(conn); err != nil {
		return empty, err
	}

	if c.Mode == ldapBindDN && c.AttributesInBind {
		// The unique search already has all attributes in the requested context.
		entry, err := c.userEntry(conn, c.UserBase, ldap.ScopeWholeSubtree, filter, attrs...)
		if err != nil {
			return empty, err
		}
		id, err := c.readIdentity(conn, entry)
		if err != nil {
			return empty, err
		}
		if err := bindLDAPUser(conn, entry.DN, password); err != nil {
			return empty, err
		}
		return id, nil
	}

	if c.UserBase != "" {
		found, err := c.userEntry(conn, c.UserBase, ldap.ScopeWholeSubtree, filter)
		if err != nil {
			return empty, err
		}
		// A direct bind using a UPN or alias can resolve to a different DN.
		if found.DN != dn {
			if err := bindLDAPUser(conn, found.DN, password); err != nil {
				return empty, err
			}
		}
		dn = found.DN
	}
	entry, err := c.userEntry(conn, dn, ldap.ScopeBaseObject, filter, attrs...)
	if err != nil {
		return empty, err
	}
	return c.readIdentity(conn, entry)
}
