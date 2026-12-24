package models_test

import (
	"slices"
	"testing"
	"time"

	"cpm/internal/models"
)

func TestNormalizeIPList(t *testing.T) {
	got, bad := models.NormalizeIPList("192.168.1.10, 10.0.0.0/8\nPrivate_Ranges 10.1.2.3/8 2001:DB8::1\n192.168.1.10")
	if bad != "" || got != "192.168.1.10\n10.0.0.0/8\nprivate_ranges\n2001:db8::1" {
		t.Fatalf("got %q bad %q", got, bad)
	}
	for _, in := range []string{"300.1.1.1", "10.0.0.0/33", "example.com"} {
		if _, bad := models.NormalizeIPList("10.0.0.1 " + in); bad != in {
			t.Errorf("%s: bad = %q", in, bad)
		}
	}
	if got, bad := models.NormalizeIPList("  "); got != "" || bad != "" {
		t.Errorf("empty: %q %q", got, bad)
	}
}

func TestAccessRuleLogic(t *testing.T) {
	r := models.AccessRule{AuthMode: models.AuthUser, Satisfy: models.SatisfyAny, AllowIPs: "10.0.0.0/8", UserIDs: []int64{1}, GroupIDs: []int64{7}}
	if !r.HasLogin() || !r.LoginSkippable() {
		t.Error("user rule with satisfy any and allow list must allow skipping the login")
	}
	if !r.AllowsUser(models.User{ID: 1}, nil) || !r.AllowsUser(models.User{ID: 2}, []int64{3, 7}) || r.AllowsUser(models.User{ID: 2}, []int64{3}) {
		t.Error("AllowsUser by user or group")
	}
	r.Satisfy = models.SatisfyAll
	if r.LoginSkippable() {
		t.Error("satisfy all never skips the login")
	}
	r.Satisfy = models.SatisfyLogin
	if r.LoginSkippable() || r.AllowList() != nil {
		t.Error("login only ignores the allow list")
	}
	r.Satisfy = models.SatisfyAll
	r.AuthMode = models.AuthPassword
	if r.AllowsUser(models.User{ID: 1}, nil) {
		t.Error("password rule does not allow users")
	}
	if (models.AccessRule{AuthMode: models.AuthNone, Satisfy: models.SatisfyAny, AllowIPs: "10.0.0.1"}).LoginSkippable() {
		t.Error("rule without login has nothing to skip")
	}
}

func TestHostServes(t *testing.T) {
	s := newStore(t)
	h := models.ProxyHost{Domains: "app.example.com, *.wild.example.com, http://plain.example.com:8081", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	if err := s.SaveProxyHost(&h); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"app.example.com":           true,
		"APP.example.com:443":       true,
		"a.wild.example.com":        true,
		"plain.example.com:8081":    true,
		"wild.example.com":          false,
		"a.b.wild.example.com":      false,
		"evil.example":              false,
		"app.example.com.evil.test": false,
	} {
		if got := s.HostServes(models.HostProxy, h.ID, name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	if s.HostServes(models.HostRedirect, h.ID, "app.example.com") || s.HostServes(models.HostProxy, 999, "app.example.com") || s.HostServes("bogus", h.ID, "app.example.com") {
		t.Error("wrong host type or id matched")
	}
}

func TestHostAccessSession(t *testing.T) {
	st := models.Settings{AccessRemember: true}
	if dur, remember := (models.HostLinks{}).AccessSession(st); dur != time.Hour || !remember {
		t.Errorf("defaults: %v %v", dur, remember)
	}
	st = models.Settings{AccessSessionHours: 8}
	if dur, remember := (models.HostLinks{}).AccessSession(st); dur != 8*time.Hour || remember {
		t.Errorf("global: %v %v", dur, remember)
	}
	if dur, remember := (models.HostLinks{SessionHours: 24, SessionRemember: models.RememberOn}).AccessSession(st); dur != 24*time.Hour || !remember {
		t.Errorf("host override: %v %v", dur, remember)
	}
	if dur, _ := (models.HostLinks{SessionHours: 5}).AccessSession(st); dur != 8*time.Hour {
		t.Errorf("invalid host hours: %v", dur)
	}

	s := newStore(t)
	h := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	h.SessionHours, h.SessionRemember = 3, models.RememberOff
	if err := s.SaveProxyHost(&h); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProxyHost(h.ID)
	if err != nil || got.SessionHours != 3 || got.SessionRemember != models.RememberOff {
		t.Fatalf("host: %+v %v", got.HostLinks, err)
	}
	if dur, remember, err := s.HostAccessSession(models.HostProxy, h.ID); err != nil || dur != 3*time.Hour || remember {
		t.Errorf("stored: %v %v %v", dur, remember, err)
	}
	if dur, remember, err := s.HostAccessSession(models.HostProxy, 999); err != nil || dur != time.Hour || !remember {
		t.Errorf("unknown host: %v %v %v", dur, remember, err)
	}
}

func TestAccessRulesStore(t *testing.T) {
	s := newStore(t)
	u := models.User{Email: "a@example.com", Name: "A", PasswordHash: "x", CanLogin: true}
	if err := s.SaveUser(&u); err != nil {
		t.Fatal(err)
	}
	site := models.User{Email: "site@example.com", PasswordHash: "x", CanLogin: true}
	if err := s.SaveUser(&site); err != nil {
		t.Fatal(err)
	}
	site.CanLogin = false
	if err := s.SaveUser(&site); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(site.ID); got.CanLogin {
		t.Error("can_login not saved")
	}
	admin := models.User{Email: "admin@example.com", PasswordHash: "x", IsAdmin: true}
	if err := s.SaveUser(&admin); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(admin.ID); !got.CanLogin {
		t.Error("admins can always log in")
	}

	g := models.Group{Name: "Team", MemberIDs: []int64{u.ID, site.ID}}
	if err := s.SaveGroup(&g); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.GetUserGroupIDs(site.ID); !slices.Equal(ids, []int64{g.ID}) {
		t.Fatalf("group ids = %v", ids)
	}

	r := models.AccessRule{Name: "Team", AuthMode: models.AuthUser, Satisfy: models.SatisfyAll,
		UserIDs: []int64{u.ID, 999}, GroupIDs: []int64{g.ID}}
	if err := s.SaveAccessRule(&r); err != nil {
		t.Fatal(err)
	}
	if taken, _ := s.AccessRuleNameTaken("team", 0); !taken {
		t.Error("names are case-insensitive")
	}
	got, err := s.GetAccessRule(r.ID)
	if err != nil || !slices.Equal(got.UserIDs, []int64{u.ID}) || !slices.Equal(got.GroupIDs, []int64{g.ID}) {
		t.Fatalf("rule: %+v %v", got, err)
	}

	h := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	h.AccessRuleIDs = []int64{r.ID}
	if err := s.SaveProxyHost(&h); err != nil {
		t.Fatal(err)
	}
	ph, _ := s.GetProxyHost(h.ID)
	if !ph.HasAccessRule(r.ID) || !ph.UsesAccessRule(got) {
		t.Fatalf("host links: %+v", ph.HostLinks)
	}
	rules, _ := s.ListAccessRules()
	if len(rules) != 1 || rules[0].UsageCount != 1 {
		t.Fatalf("list: %+v", rules)
	}
	usage, _ := s.AccessRuleUsage()
	if len(usage[r.ID]) != 1 || usage[r.ID][0].Domains != "app.example.com" {
		t.Fatalf("usage: %+v", usage)
	}

	all := models.AccessRule{Name: "Blacklist", AuthMode: models.AuthNone, Satisfy: models.SatisfyAll, DenyIPs: "198.51.100.7", ApplyAll: true}
	if err := s.SaveAccessRule(&all); err != nil {
		t.Fatal(err)
	}
	links := ph.HostLinks
	links.Apply(models.LinkChange{AccessRuleIDs: []int64{r.ID, all.ID}, AllAccessRuleIDs: []int64{all.ID}})
	if len(links.AccessRuleIDs) != 0 || !slices.Equal(links.ExcludedAccessRuleIDs, []int64{all.ID}) {
		t.Fatalf("after remove: %+v", links)
	}
	if err := s.SetHostLinks(models.HostProxy, h.ID, links); err != nil {
		t.Fatal(err)
	}
	ph, _ = s.GetProxyHost(h.ID)
	if ph.UsesAccessRule(all) || ph.UsesAccessRule(got) {
		t.Fatalf("excluded apply-all rule still used: %+v", ph.HostLinks)
	}

	if err := s.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetAccessRule(r.ID); len(got.GroupIDs) != 0 {
		t.Error("deleting a group must unlink it from rules")
	}
	if err := s.DeleteAccessRule(all.ID); err != nil {
		t.Fatal(err)
	}
	if ph, _ = s.GetProxyHost(h.ID); len(ph.ExcludedAccessRuleIDs) != 0 {
		t.Error("deleting a rule must drop its exclusions")
	}
}
