package export

import (
	"slices"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// secretSettings are the SettingKeys that hold a secret.
var secretSettings = []string{
	models.KeyCloudflareAPIToken,
	models.KeyTurnstileSecretKey,
	models.KeyMailPassword,
}

// omitSecrets clears every secret CPM knows of. Free text (sets, extra config,
// global options) is left as it is: CPM cannot tell what is secret in there.
func (b *Bundle) omitSecrets() {
	b.SecretsOmitted = true
	// The generated config repeats the tokens of the plugins.
	b.Caddyfile = ""
	for _, k := range secretSettings {
		delete(b.Settings, k)
	}
	for i := range b.Plugins {
		p := &b.Plugins[i]
		def, _ := caddy.PluginByKey(p.Key)
		public := map[string]string{}
		for k, v := range p.Settings {
			if def.PublicSetting(k) {
				public[k] = v
			}
		}
		p.Settings = public
	}
	for i := range b.Certificates {
		b.Certificates[i].KeyPEM = ""
	}
	for i := range b.Users {
		b.Users[i].PasswordHash = ""
	}
	for i := range b.AccessRules {
		b.AccessRules[i].PasswordHash = ""
	}
}

// keepSecret returns the current secret when the bundle leaves it out.
func (a *applier) keepSecret(v, current string) string {
	if a.b.SecretsOmitted && v == "" {
		return current
	}
	return v
}

// keepSettings adds the secrets of this installation to the settings of the
// bundle, so writing them changes nothing.
func (a *applier) keepSettings() error {
	if !a.b.SecretsOmitted {
		return nil
	}
	cur, err := a.tx.SettingValues()
	if err != nil {
		return err
	}
	in := a.b.Settings
	// A site key only works with its own secret key; mixing two widgets would
	// refuse every login.
	siteKey, ok := in[models.KeyTurnstileSiteKey]
	if (ok || a.replace) && siteKey != cur[models.KeyTurnstileSiteKey] &&
		in[models.KeyTurnstileSecretKey] == "" && cur[models.KeyTurnstileSecretKey] != "" {
		in[models.KeyTurnstileSiteKey] = cur[models.KeyTurnstileSiteKey]
		in[models.KeyTurnstileEnabled] = cur[models.KeyTurnstileEnabled]
		a.missing("backup.secret_turnstile_kept")
	}
	for _, k := range secretSettings {
		in[k] = a.keepSecret(in[k], cur[k])
	}
	return nil
}

// missingSettings reports the settings that do not work without their secret.
func (a *applier) missingSettings() error {
	if !a.b.SecretsOmitted {
		return nil
	}
	st, err := a.tx.GetSettings()
	if err != nil {
		return err
	}
	if st.TurnstileEnabled && st.TurnstileSiteKey != "" && st.TurnstileSecretKey == "" {
		a.missing("backup.secret_turnstile")
	}
	if st.MailConfigured() && st.MailUsername != "" && st.MailPassword == "" {
		a.missing("backup.secret_mail")
	}
	return nil
}

// disablePlugins switches off the imported plugins that lack a secret: Caddy
// would refuse the whole import because of them. It runs last, as some
// plugins look at the hosts.
func (a *applier) disablePlugins() error {
	if !a.b.SecretsOmitted {
		return nil
	}
	in, err := caddy.LoadInput(a.tx)
	if err != nil {
		return err
	}
	var off []error
	for _, bp := range a.b.Plugins {
		reason := caddy.MissingSecret(in, bp.Key)
		if reason == nil {
			continue
		}
		p := in.Plugins[bp.Key]
		p.Enabled = false
		if err := a.tx.SavePlugin(p); err != nil {
			return err
		}
		def, _ := caddy.PluginByKey(bp.Key)
		off = append(off, i18n.Errorf("backup.secret_plugin", def.Name, reason))
	}
	// First, because a security plugin may be among them.
	a.stats.MissingSecrets = slices.Concat(off, a.stats.MissingSecrets)
	return nil
}

func (a *applier) missing(key string, args ...any) {
	a.stats.MissingSecrets = append(a.stats.MissingSecrets, i18n.Errorf(key, args...))
}
