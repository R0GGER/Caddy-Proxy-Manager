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
		Name:        "block_exploits",
		Description: "sets.tpl.block_exploits",
		Body:        blockExploits,
	},
	{
		Name:        "compression",
		Description: "sets.tpl.compression",
		Body:        "encode zstd gzip",
	},
}

// Regexes write literal braces as \x7b and \x7d: the set form rejects bodies
// whose { and } counts differ.
const blockExploits = `# Methods used for cross-site tracing / debugging
@exploit_method method TRACE TRACK DEBUG
respond @exploit_method 405

# Path traversal, local file inclusion, null bytes
@exploit_traversal vars_regexp {http.request.uri} ` + "`" + `(?i)(\.\.|%2e%2e|\.%2e|%2e\.|%252e%252e)(/|\\|%2f|%5c|%252f)|/etc/(passwd|shadow|group|hosts)|/proc/self/|win\.ini|%00|%2500` + "`" + `
respond @exploit_traversal 403

# Stream wrappers / remote file inclusion, CRLF header injection
@exploit_inject vars_regexp {http.request.uri} ` + "`" + `(?i)(php|phar|zip|expect|glob|file|gopher|dict|ldaps?|rmi|jar)(:|%3a)(/|%2f)(/|%2f)|(%0d|%0a)+(set-cookie|location|content-type|content-length)(:|%3a)` + "`" + `
respond @exploit_inject 403

# SQL injection
@exploit_sqli vars_regexp {query} ` + "`" + `(?i)union(%20|\+|\s|/\*.*?\*/|%2f%2a.*?%2a%2f)+(all(%20|\+|\s)+)?select|select.+from.+information_schema|(sleep|benchmark|pg_sleep)(%20|\+|\s)*(\(|%28)(%20|\+|\s)*\d|waitfor(%20|\+|\s)+delay|(%27|')(%20|\+|\s)*(or|and)(%20|\+|\s)+(%27|'|\d)+(%20|\+|\s)*(=|%3d|like)|load_file(\(|%28)|into(%20|\+|\s)+(out|dump)file|xp_cmdshell|@@version` + "`" + `
respond @exploit_sqli 403

# Cross-site scripting
@exploit_xss vars_regexp {query} ` + "`" + `(?i)(<|%3c|%253c)(%20|\+|\s|/)*(script|iframe|object|embed|svg|math|img|body|details)[^a-z]|(javascript|vbscript)(%20|\s)*(:|%3a)|on(error|load|mouseover|focus|toggle|begin|animationstart)(%20|\+|\s)*(=|%3d)|document(\.|%2e)(cookie|domain|write)|(alert|confirm)(%20|\s)*(\(|%28|\x60|%60)` + "`" + `
respond @exploit_xss 403

# Remote code execution: Log4Shell, template injection, Spring4Shell, OGNL, shell commands
@exploit_rce vars_regexp {http.request.uri} ` + "`" + `(?i)(\$|%24)(\x7b|%7b)(jndi|env|sys|java|lower|upper|::-)|(\x7b|%7b)(\x7b|%7b)[^\x7d]*(__class__|__globals__|config|self\.|request\.|7\*7)|class(\.|%2e)module(\.|%2e)classloader|(%25|%)(\x7b|%7b)[^\x7d]*(#|%23)(context|_memberaccess)|(;|%3b|\||%7c|\x60|%60|(\$|%24)(\(|%28))(%20|\+|\s)*((id|whoami|uname|wget|curl|nc|ncat|bash|sh|powershell)(%20|\+|\s|;|%3b|&|$)|cat(%20|\+|\s)+/etc)` + "`" + `
respond @exploit_rce 403

# Secrets, backups and known-vulnerable files
@exploit_files path_regexp ` + "`" + `(?i)/\.(env|git|svn|hg|bzr|aws|ssh|docker|npmrc|pypirc|htaccess|htpasswd|ds_store|idea|vscode)([./]|$)|/(wp-config|configuration|localsettings)\.php|\.(bak|old|orig|save|swp|sql|sqlite3?)$|~$|/vendor/phpunit/|/eval-stdin\.php` + "`" + `
respond @exploit_files 403

# Exploits in headers (Log4Shell, Shellshock) and scanner user agents
@exploit_headers expression ` + "`" + `{http.request.header.User-Agent}.matches("(?i)([$]\x7b|%24%7b)(jndi|env|sys|java|lower|upper|::-)|[(][)] *\x7b|sqlmap|nikto|dirbuster|gobuster|feroxbuster|ffuf|wfuzz|nessus|openvas|acunetix|netsparker|masscan|zgrab|nuclei|wpscan|joomscan|fimap|libwhisker|jbrofuzz|webshag|havij|commix|w3af|arachni|whatweb") || {http.request.header.Referer}.matches("(?i)([$]\x7b|%24%7b)(jndi|env|sys|java)|[(][)] *\x7b") || {http.request.header.X-Api-Version}.matches("[$]\x7b")` + "`" + `
respond @exploit_headers 403`

func (k setKind) template(name string) (setTemplate, bool) {
	for _, t := range k.Templates {
		if t.Name == name {
			return t, true
		}
	}
	return setTemplate{}, false
}
