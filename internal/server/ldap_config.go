package server

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

const (
	ldapBindDN   = "bind_dn"
	ldapDirect   = "direct"
	ldapPlain    = "unencrypted"
	ldapTLS      = "ldaps"
	ldapStartTLS = "starttls"
)

// LDAPConfig describes one directory. Authentication and attribute reads can
// run under different identities when the directory limits self-service reads.
type LDAPConfig struct {
	Enabled                                       bool
	Mode, Host, SecurityProtocol                  string
	Port, TimeoutSeconds                          int
	CA, BindDN, BindPassword                      string
	UserBase, UserDN, Filter, IDAttribute         string
	AttributesInBind                              bool
	Domain, AdminFilter                           string
	GroupsEnabled                                 bool
	GroupDN, GroupFilter, GroupMemberUID, UserUID string
}

func (c *LDAPConfig) defaults() {
	if c.Mode == "" {
		c.Mode = ldapBindDN
	}
	if c.SecurityProtocol == "" {
		c.SecurityProtocol = ldapStartTLS
	}
	if c.Port == 0 {
		c.Port = 389
		if c.SecurityProtocol == ldapTLS {
			c.Port = 636
		}
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 8
	}
	if c.Filter == "" {
		c.Filter = "(uid=%s)"
	}
	if c.IDAttribute == "" {
		c.IDAttribute = "dn"
	}
	if c.GroupMemberUID == "" {
		c.GroupMemberUID = "member"
	}
	if c.UserUID == "" {
		c.UserUID = "dn"
	}
}

// Only the SQLite reader knows about the previous URL and template format.
func loadLDAPConfig(data []byte) (LDAPConfig, error) {
	var saved struct {
		LDAPConfig
		URL, BaseDN, UserFilter string
		PlainLDAP               bool
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return LDAPConfig{}, err
	}
	c := saved.LDAPConfig
	if saved.Mode == "" && (saved.URL != "" || saved.UserFilter != "" || saved.BaseDN != "") {
		c.UserBase, c.AttributesInBind = saved.BaseDN, true
		c.Filter = strings.NewReplacer("%", "%%", "{username}", "%s", "{user}", "%u", "{domain}", "%d").Replace(saved.UserFilter)
		c.Host = saved.URL
		if u, err := url.Parse(saved.URL); err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "ldap" || u.Scheme == "ldaps") {
			c.Host = u.Hostname()
			c.Port, _ = strconv.Atoi(u.Port())
			if u.Scheme == "ldaps" {
				c.SecurityProtocol = ldapTLS
			} else if saved.PlainLDAP {
				c.SecurityProtocol = ldapPlain
			}
		}
	}
	c.defaults()
	return c, nil
}

var ldapAttribute = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9-]*$")
var ldapPlaceholder = regexp.MustCompile("%(\\[1\\]s|[sud%])")

func ldapTemplate(template, login string, escape func(string) string) (string, bool) {
	user, domain, _ := strings.Cut(login, "@")
	hasName := false
	value := ldapPlaceholder.ReplaceAllStringFunc(template, func(token string) string {
		switch token {
		case "%%":
			return "%"
		case "%d":
			return escape(domain)
		case "%u":
			hasName = true
			return escape(user)
		default:
			hasName = true
			return escape(login)
		}
	})
	return value, hasName
}

func (c LDAPConfig) checkLoginName(name string) error {
	user, domain, hasDomain := strings.Cut(name, "@")
	if user == "" || len(name) > 512 || strings.ContainsRune(name, 0) || hasDomain && (domain == "" || strings.Contains(domain, "@")) {
		return errLDAPCredentials
	}
	if c.Domain != "" && !strings.EqualFold(domain, c.Domain) {
		return fmt.Errorf("%w：登录名必须使用 @%s 后缀", errLDAPCredentials, c.Domain)
	}
	return nil
}

func (c LDAPConfig) timeout() time.Duration { return time.Duration(c.TimeoutSeconds) * time.Second }

func (c LDAPConfig) tlsConfig() (*tls.Config, error) {
	if c.SecurityProtocol == ldapPlain {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.CA != "" {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, errors.New("无法读取 CA 证书，请提供 PEM 格式")
		}
		cfg.RootCAs = roots
	}
	return cfg, nil
}

func validLDAPDN(dn string) bool {
	parsed, err := ldap.ParseDN(dn)
	return err == nil && len(parsed.RDNs) != 0
}

func (c LDAPConfig) validate() error {
	if c.SecurityProtocol != ldapPlain && c.SecurityProtocol != ldapTLS && c.SecurityProtocol != ldapStartTLS {
		return errors.New("请选择 LDAP 安全协议")
	}
	if c.Port < 1 || c.Port > 65535 || c.TimeoutSeconds < 1 || c.TimeoutSeconds > 60 {
		return errors.New("LDAP 端口应为 1 到 65535，超时应为 1 到 60 秒")
	}
	for _, h := range strings.Split(c.Host, ",") {
		host := strings.TrimSpace(h)
		if host == "" || (net.ParseIP(host) == nil && strings.ContainsAny(host, " \t\r\n/:@?#[]\\")) {
			return errors.New("请输入 LDAP 主机名或 IP，不包含协议和端口")
		}
	}
	if strings.ContainsAny(c.Domain, "@ \t\r\n") || !ldapAttribute.MatchString(c.IDAttribute) {
		return errors.New("请检查允许登录域和用户标识属性")
	}
	if c.UserBase != "" && !validLDAPDN(c.UserBase) {
		return errors.New("用户搜索基准 DN 格式无效")
	}
	switch c.Mode {
	case ldapBindDN:
		if c.UserBase == "" {
			return errors.New("绑定 DN 模式需要用户搜索基准 DN")
		}
		if (c.BindDN == "") != (c.BindPassword == "") {
			return errors.New("请同时填写绑定 DN 和密码，或同时留空以匿名搜索")
		}
	case ldapDirect:
		dn, named := ldapTemplate(c.UserDN, "reader", ldap.EscapeDN)
		upn := c.UserBase != "" && (strings.Contains(dn, "@") || c.UserDN == "%s" || c.UserDN == "%[1]s")
		if !named || !validLDAPDN(dn) && !upn {
			return errors.New("用户 DN 模板须包含 %s；使用 UPN 时还需填写用户搜索基准 DN")
		}
	default:
		return errors.New("请选择 LDAP 绑定模式")
	}
	filter, named := ldapTemplate(c.Filter, "reader", ldap.EscapeFilter)
	if !named && (c.Mode != ldapDirect || c.UserBase != "") {
		return errors.New("搜索用户的过滤器须包含 %s")
	}
	if _, err := ldap.CompileFilter(filter); err != nil {
		return errors.New("用户过滤器格式无效")
	}
	if c.AdminFilter != "" {
		if _, err := ldap.CompileFilter(c.AdminFilter); err != nil {
			return errors.New("管理员过滤器格式无效")
		}
	}
	if c.GroupsEnabled {
		if !validLDAPDN(c.GroupDN) || !ldapAttribute.MatchString(c.GroupMemberUID) || !ldapAttribute.MatchString(c.UserUID) {
			return errors.New("请检查组搜索基准 DN、组成员属性和用户成员标识")
		}
		if c.GroupFilter != "" {
			if _, err := ldap.CompileFilter(c.GroupFilter); err != nil {
				return errors.New("组过滤器格式无效")
			}
		}
	}
	return nil
}
