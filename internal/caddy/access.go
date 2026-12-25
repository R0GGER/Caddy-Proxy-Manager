package caddy

import (
	"strconv"
	"strings"

	"cpm/internal/access"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// accessRouteName is the named route with the access checks of one host.
// It is invoked instead of wrapped in `route`: Caddy orders `invoke` before
// `handle`, so handle blocks from snippets or advanced config cannot skip it.
func accessRouteName(kind string, id int64) string {
	return ReservedPrefix + "access_" + kind + "_" + strconv.FormatInt(id, 10)
}

// hostAccessRules returns the access rules that protect a host: the
// apply-to-all ones it does not exclude, then the linked ones.
func hostAccessRules(all []models.AccessRule, links models.HostLinks) []models.AccessRule {
	var out []models.AccessRule
	for _, r := range all {
		if r.ApplyAll && links.UsesAccessRule(r) {
			out = append(out, r)
		}
	}
	for _, r := range all {
		if !r.ApplyAll && links.UsesAccessRule(r) {
			out = append(out, r)
		}
	}
	return out
}

// accessRoute renders the body of the named route for rules. All deny lists
// come first, then the allow lists, then the login of the one rule that has
// one. tail holds directives that must run after the checks, such as the
// redir of a redirect host.
func accessRoute(s models.Settings, kind string, hostID int64, domains []string, rules []models.AccessRule, tail []string) ([]string, error) {
	var login *models.AccessRule
	for i := range rules {
		if !rules[i].HasLogin() {
			continue
		}
		if login != nil {
			return nil, i18n.Errorf("generator.access_two_logins", strings.Join(domains, ", "), login.Name, rules[i].Name)
		}
		login = &rules[i]
	}
	addr := strings.TrimSpace(s.AccessAddress)
	if login != nil && addr == "" {
		return nil, i18n.Errorf("generator.access_no_address", login.Name)
	}

	var out []string
	for _, h := range access.Headers {
		out = append(out, "request_header -"+h)
	}
	for _, r := range rules {
		if deny := r.DenyList(); len(deny) > 0 {
			m := "@" + ReservedPrefix + "deny_" + strconv.FormatInt(r.ID, 10)
			out = append(out, m+" client_ip "+strings.Join(deny, " "), "error "+m+" 403")
		}
	}
	for _, r := range rules {
		if allow := r.AllowList(); len(allow) > 0 && !r.LoginSkippable() {
			m := "@" + ReservedPrefix + "outside_" + strconv.FormatInt(r.ID, 10)
			out = append(out, m+" not client_ip "+strings.Join(allow, " "), "error "+m+" 403")
		}
	}
	if login != nil {
		id := strconv.FormatInt(login.ID, 10)
		host := access.HostRef(kind, hostID)
		// CPM limits failed logins per address, so it gets the client IP that
		// Caddy determined instead of a list the visitor can add to.
		out = append(out, "reverse_proxy "+access.Prefix+"/* "+addr+" {\n\theader_up "+access.RuleHeader+" "+id+
			"\n\theader_up "+access.HostHeader+" "+host+"\n\theader_up X-Forwarded-For {client_ip}\n}")
		matcher := ""
		if login.LoginSkippable() {
			matcher = "@" + ReservedPrefix + "login_" + id
			out = append(out, matcher+" not client_ip "+strings.Join(login.AllowList(), " "))
			matcher += " "
		}
		out = append(out, "forward_auth "+matcher+addr+" {\n\turi "+access.Prefix+"/verify?rule="+id+"&host="+host+
			"\n\tcopy_headers "+strings.Join(access.Headers, " ")+"\n}")
	}
	out = append(out, tail...)
	// Caddy sorts the directives of a named route like a site block; only a
	// route block keeps the order above.
	return []string{"route {\n\t" + strings.ReplaceAll(strings.Join(out, "\n"), "\n", "\n\t") + "\n}"}, nil
}
