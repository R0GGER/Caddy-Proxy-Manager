package web

// setTemplate is a ready-made set that can be activated from the list page.
// Description is a message key.
type setTemplate struct {
	Name        string
	Description string
	Body        string
}

const secHeaderLines = `	Strict-Transport-Security "max-age=31536000; includeSubDomains; preload"
	X-Content-Type-Options "nosniff"
	X-Frame-Options "SAMEORIGIN"
	Content-Security-Policy "upgrade-insecure-requests"
	Referrer-Policy "strict-origin-when-cross-origin"
	Permissions-Policy interest-cohort=()
	-Server
	-X-Powered-By
	-Via
`

var headerTemplates = []setTemplate{
	{
		Name:        "cloudflare_headers",
		Description: "sets.tpl.cloudflare_headers",
		Body: `request_header X-Real-IP {http.request.header.CF-Connecting-IP}
request_header X-Country {http.request.header.CF-IPCountry}`,
	},
	{
		Name:        "sec_headers",
		Description: "sets.tpl.sec_headers",
		Body:        "header {\n" + secHeaderLines + "}",
	},
	{
		Name:        "sec_headers_nocache",
		Description: "sets.tpl.sec_headers_nocache",
		Body: "header {\n" + secHeaderLines + `	Cache-Control "no-store, no-cache, must-revalidate"
	Pragma "no-cache"
	Expires "0"
}`,
	},
}

var snippetTemplates = []setTemplate{
	{
		Name:        "block_ai_bots",
		Description: "sets.tpl.block_ai_bots",
		Body: `@ai_bots header_regexp User-Agent (?i)(GPTBot|ChatGPT-User|OAI-SearchBot|ClaudeBot|Claude-Web|anthropic-ai|CCBot|Google-Extended|PerplexityBot|Bytespider|Amazonbot|Applebot-Extended|meta-externalagent|FacebookBot|cohere-ai|Diffbot|ImagesiftBot|YouBot|Omgilibot|Timpibot)
respond @ai_bots 403`,
	},
	{
		Name:        "compression",
		Description: "sets.tpl.compression",
		Body:        "encode zstd gzip",
	},
}

func (k setKind) template(name string) (setTemplate, bool) {
	for _, t := range k.Templates {
		if t.Name == name {
			return t, true
		}
	}
	return setTemplate{}, false
}
