package main

import "regexp"

// Categories, in the order the identification table shows them.
const (
	catServer    = "Web server"
	catApp       = "Application"
	catFramework = "Framework"
	catLanguage  = "Language"
	catOS        = "OS"
	catProxy     = "Proxy"
	catCDN       = "CDN / WAF"
	catHosting   = "Hosting"
	catJS        = "JavaScript"
	catService   = "Third party"
)

var categoryOrder = []string{
	catServer, catApp, catFramework, catLanguage, catOS,
	catProxy, catCDN, catHosting, catJS, catService,
}

// signature recognizes one technology in one kind of signal. key limits it to
// one header or meta name. pattern is matched against the signal's value
// (cookie signals carry only a name, so it is matched against that); its first
// non-empty group is the version. A nil pattern matches on presence alone.
type signature struct {
	category string
	name     string
	kind     Kind
	key      string
	pattern  *regexp.Regexp
}

func header(category, name, key, pattern string) signature {
	return signature{category, name, KindHeader, key, compile(pattern)}
}

func match(category, name string, kind Kind, pattern string) signature {
	return signature{category, name, kind, "", compile(pattern)}
}

func generator(category, name, pattern string) signature {
	return signature{category, name, KindMeta, "generator", compile(pattern)}
}

func compile(pattern string) *regexp.Regexp {
	if pattern == "" {
		return nil
	}
	return regexp.MustCompile(pattern)
}

var signatures = []signature{
	// Server header: web servers.
	header(catServer, "Microsoft IIS", "Server", `^Microsoft-IIS(?:/([\d.]+))?`),
	header(catServer, "Microsoft HTTP.sys", "Server", `^Microsoft-HTTPAPI(?:/([\d.]+))?`),
	header(catServer, "nginx", "Server", `^nginx(?:/([\d.]+))?`),
	header(catServer, "OpenResty", "Server", `^openresty(?:/([\d.]+))?`),
	header(catServer, "Tengine", "Server", `^Tengine(?:/([\d.]+))?`),
	header(catServer, "Apache httpd", "Server", `^Apache(?:/([\d.]+))?(?:\s|$)`),
	header(catServer, "Apache Tomcat", "Server", `^Apache-Coyote`),
	header(catServer, "IBM HTTP Server", "Server", `^IBM_HTTP_Server(?:/([\d.]+))?`),
	header(catServer, "Oracle HTTP Server", "Server", `^Oracle-HTTP-Server`),
	header(catServer, "Oracle WebLogic", "Server", `^WebLogic`),
	header(catServer, "Caddy", "Server", `^Caddy`),
	header(catServer, "LiteSpeed", "Server", `^LiteSpeed`),
	header(catServer, "lighttpd", "Server", `^lighttpd(?:/([\d.]+))?`),
	header(catServer, "Jetty", "Server", `^Jetty(?:\(([\w.-]+)\))?`),
	header(catServer, "Kestrel", "Server", `^Kestrel`),
	header(catServer, "Python http.server", "Server", `^(?:BaseHTTP|SimpleHTTP)/[\d.]+ Python/([\d.]+)`),
	header(catServer, "Werkzeug", "Server", `^Werkzeug(?:/([\d.]+))?`),
	header(catServer, "Gunicorn", "Server", `^gunicorn(?:/([\d.]+))?`),
	header(catServer, "Uvicorn", "Server", `^uvicorn`),
	header(catServer, "Hypercorn", "Server", `^hypercorn`),
	header(catServer, "Waitress", "Server", `^waitress`),
	header(catServer, "Tornado", "Server", `^TornadoServer(?:/([\d.]+))?`),
	header(catServer, "CherryPy", "Server", `^CherryPy(?:/([\d.]+))?`),
	header(catServer, "WEBrick", "Server", `^WEBrick(?:/([\d.]+))?`),
	header(catServer, "Cowboy", "Server", `^Cowboy`),

	// Server header: components and operating system listed after the server.
	header(catLanguage, "PHP", "Server", `\bPHP/([\d.]+)`),
	header(catLanguage, "Python", "Server", `\bPython/([\d.]+)`),
	header(catFramework, "OpenSSL", "Server", `\bOpenSSL/([\w.]+)`),
	header(catOS, "Ubuntu", "Server", `\(Ubuntu\)`),
	header(catOS, "Debian", "Server", `\(Debian\)`),
	header(catOS, "CentOS", "Server", `\(CentOS[^)]*\)`),
	header(catOS, "Red Hat", "Server", `\(Red Hat[^)]*\)`),
	header(catOS, "Rocky Linux", "Server", `\(Rocky[^)]*\)`),
	header(catOS, "AlmaLinux", "Server", `\(AlmaLinux\)`),
	header(catOS, "Fedora", "Server", `\(Fedora[^)]*\)`),
	header(catOS, "Amazon Linux", "Server", `\(Amazon[^)]*\)`),
	header(catOS, "FreeBSD", "Server", `\(FreeBSD\)`),
	header(catOS, "Windows", "Server", `\(Win(?:32|64)\)`),

	// Proxies.
	header(catProxy, "Caddy", "Via", `\bCaddy\b`),
	header(catProxy, "Varnish", "Via", `(?i)\bvarnish\b`),
	header(catProxy, "Varnish", "X-Varnish", ""),
	header(catProxy, "Squid", "Via", `(?i)\(squid(?:/([\d.]+))?`),
	header(catProxy, "Kong", "Via", `(?i)\bkong/([\d.]+)`),
	header(catProxy, "Envoy", "Server", `^envoy`),
	header(catProxy, "Envoy", "X-Envoy-Upstream-Service-Time", ""),
	header(catProxy, "Istio", "Server", `^istio-envoy`),
	match(catProxy, "Traefik", KindCert, `TRAEFIK DEFAULT CERT`),
	match(catProxy, "Caddy", KindCert, `Caddy Local Authority`),
	match(catProxy, "Kubernetes ingress-nginx", KindCert, `Kubernetes Ingress Controller Fake Certificate`),
	match(catProxy, "F5 BIG-IP", KindCookie, `^(?:BIGipServer|MRHSession|F5_)`),
	match(catProxy, "Citrix NetScaler", KindCookie, `^(?:NSC_|citrix_ns_id)`),
	header(catProxy, "AWS Elastic Load Balancer", "Server", `^awselb(?:/([\d.]+))?`),
	match(catProxy, "AWS Elastic Load Balancer", KindCookie, `^AWSALB`),
	header(catProxy, "Google Cloud Load Balancer", "Via", `^[\d.]+ google$`),

	// CDN and WAF.
	header(catCDN, "Cloudflare", "Server", `^cloudflare`),
	header(catCDN, "Cloudflare", "Cf-Ray", ""),
	match(catCDN, "Cloudflare", KindCookie, `^(?:__cf_bm|cf_clearance|__cfruid)$`),
	header(catCDN, "Amazon CloudFront", "X-Amz-Cf-Id", ""),
	header(catCDN, "Amazon CloudFront", "Via", `\(CloudFront\)`),
	match(catCDN, "Amazon CloudFront", KindDNS, `\.cloudfront\.net\.?$`),
	header(catCDN, "Fastly", "X-Served-By", `^cache-`),
	header(catCDN, "Fastly", "X-Fastly-Request-Id", ""),
	match(catCDN, "Fastly", KindDNS, `\.fastly(?:lb)?\.net\.?$`),
	header(catCDN, "Akamai", "Server", `^Akamai`),
	match(catCDN, "Akamai", KindCookie, `^(?:ak_bmsc|bm_sv|bm_sz|_abck)$`),
	match(catCDN, "Akamai", KindDNS, `\.(?:akamai|akamaiedge|akamaitechnologies|edgekey|edgesuite)\.(?:net|com)\.?$`),
	header(catCDN, "Azure Front Door", "X-Azure-Ref", ""),
	match(catCDN, "Azure Front Door", KindDNS, `\.azurefd\.net\.?$`),
	header(catCDN, "Imperva", "X-Iinfo", ""),
	header(catCDN, "Imperva", "X-Cdn", `(?i)imperva|incapsula`),
	match(catCDN, "Imperva", KindCookie, `^(?:incap_ses_|visid_incap_)`),
	header(catCDN, "Sucuri", "X-Sucuri-Id", ""),
	header(catCDN, "Bunny CDN", "Server", `^BunnyCDN`),

	// Hosting.
	header(catHosting, "Vercel", "X-Vercel-Id", ""),
	header(catHosting, "Netlify", "X-Nf-Request-Id", ""),
	header(catHosting, "GitHub Pages", "Server", `^GitHub\.com$`),
	header(catHosting, "Fly.io", "Fly-Request-Id", ""),
	header(catHosting, "Heroku", "Via", `\b(?:vegur|heroku-router)\b`),
	header(catHosting, "Render", "X-Render-Origin-Server", ""),
	header(catHosting, "Amazon S3", "Server", `^AmazonS3`),
	header(catHosting, "Google", "Server", `^(?:Google Frontend|gws|ESF|GSE)$`),
	match(catHosting, "Google", KindDNS, `\.1e100\.net\.?$`),
	match(catHosting, "Google Cloud", KindDNS, `\.googleusercontent\.com\.?$`),
	match(catHosting, "Amazon AWS", KindDNS, `\.(?:amazonaws\.com|awsglobalaccelerator\.com)\.?$`),
	match(catHosting, "Azure App Service", KindDNS, `\.azurewebsites\.net\.?$`),
	match(catHosting, "Azure App Service", KindCookie, `^ARRAffinity`),
	match(catHosting, "Azure", KindDNS, `\.cloudapp\.(?:azure\.com|net)\.?$`),
	match(catHosting, "Hetzner", KindDNS, `\.your-server\.de\.?$`),
	match(catHosting, "Linode", KindDNS, `\.(?:linodeusercontent|members\.linode)\.com\.?$`),
	match(catHosting, "OVH", KindDNS, `\.ovh\.(?:net|ca|us)\.?$`),
	header(catHosting, "WP Engine", "X-Powered-By", `^WP Engine`),
	header(catHosting, "Plesk", "X-Powered-By", `^Plesk`),

	// Languages and frameworks.
	header(catFramework, "ASP.NET", "X-Powered-By", `^ASP\.NET`),
	header(catFramework, "ASP.NET", "X-Aspnet-Version", `^([\d.]+)`),
	match(catFramework, "ASP.NET", KindCookie, `^(?:ASP\.NET_SessionId|\.ASPXAUTH|\.ASPXANONYMOUS)$`),
	header(catFramework, "ASP.NET MVC", "X-Aspnetmvc-Version", `^([\d.]+)`),
	match(catFramework, "ASP.NET", KindBody, `Server Error in '[^']*' Application`),
	match(catFramework, "ASP.NET Web Forms", KindBody, `name="__VIEWSTATE"`),
	match(catFramework, "ASP.NET Web Forms", KindAsset, `(?i)/(?:Web|Script)Resource\.axd\b`),
	match(catFramework, "ASP.NET Core", KindCookie, `^\.AspNetCore\.`),
	match(catFramework, "Classic ASP", KindCookie, `^ASPSESSIONID`),
	header(catLanguage, "PHP", "X-Powered-By", `^PHP(?:/([\d.]+))?`),
	match(catLanguage, "PHP", KindCookie, `^PHPSESSID$`),
	match(catLanguage, "Java", KindCookie, `^JSESSIONID`),
	header(catLanguage, "Java", "X-Powered-By", `^(?:Servlet|JSP|JSF)`),
	header(catFramework, "Express", "X-Powered-By", `^Express$`),
	match(catFramework, "Express", KindCookie, `^connect\.sid$`),
	match(catFramework, "Express", KindBody, `<pre>Cannot GET /`),
	header(catFramework, "Next.js", "X-Powered-By", `^Next\.js(?: ([\d.]+))?`),
	match(catFramework, "Next.js", KindAsset, `/_next/static/`),
	header(catFramework, "Nuxt", "X-Powered-By", `^Nuxt`),
	match(catFramework, "Nuxt", KindAsset, `/_nuxt/`),
	match(catFramework, "Laravel", KindCookie, `^laravel_session$`),
	match(catFramework, "CakePHP", KindCookie, `^(?:CAKEPHP|CakeCookie)`),
	match(catFramework, "CodeIgniter", KindCookie, `^ci_session$`),
	match(catFramework, "Django", KindCookie, `^(?:csrftoken|django_language)$`),
	match(catFramework, "Django", KindBody, `seeing this error because you have <code>DEBUG = True</code>`),
	match(catFramework, "Flask / Werkzeug", KindBody, `The requested URL was not found on the server\. If you entered the URL manually please check your spelling and try again\.`),
	match(catFramework, "FastAPI / Starlette", KindBody, `^\{"detail":"Not Found"\}$`),
	header(catFramework, "Ruby Rack", "X-Runtime", `^\d+\.\d+$`),
	match(catFramework, "Ruby Rack", KindCookie, `^rack\.session$`),
	match(catFramework, "Ruby on Rails", KindBody, `The page you were looking for doesn't exist \(404\)`),
	header(catFramework, "Phusion Passenger", "X-Powered-By", `Phusion Passenger(?:\(R\))?(?: ([\d.]+))?`),
	match(catFramework, "Spring Boot", KindBody, `<h1>Whitelabel Error Page</h1>`),
	header(catFramework, "Spring Boot", "X-Application-Context", ""),
	generator(catFramework, "Astro", `^Astro(?: v?([\d.]+))?`),
	generator(catFramework, "Hugo", `^Hugo(?: ([\d.]+))?`),
	generator(catFramework, "Jekyll", `^Jekyll(?: v?([\d.]+))?`),
	generator(catFramework, "Gatsby", `^Gatsby(?: ([\d.]+))?`),
	generator(catFramework, "Docusaurus", `^Docusaurus(?: v?([\d.]+))?`),

	// Error and default pages that name the server.
	match(catServer, "nginx", KindBody, `<center>nginx(?:/([\d.]+))?</center>|<title>Welcome to nginx!</title>`),
	match(catServer, "OpenResty", KindBody, `<center>openresty(?:/([\d.]+))?</center>`),
	match(catServer, "Apache httpd", KindBody, `<address>Apache(?:/([\d.]+))?[^<]*Server at `),
	match(catServer, "Apache Tomcat", KindBody, `<h3>Apache Tomcat(?:/([\d.]+))?`),
	match(catServer, "Python http.server", KindBody, `Error code explanation: (?:HTTPStatus\.\w+|\d{3}) - `),
	match(catServer, "Microsoft IIS", KindBody, `<title>IIS (?:([\d.]+) Detailed Error|Windows(?: Server)?</title>)|<h2>404 - File or directory not found\.</h2>`),
	match(catServer, "Microsoft HTTP.sys", KindBody, `<hr><p>HTTP Error \d{3}\. `),
	match(catServer, "Jetty", KindBody, `Powered by Jetty:// ?([\d.]+\w*)?`),
	match(catServer, "Go net/http", KindBody, `^404 page not found\s*$`),

	// Applications.
	generator(catApp, "WordPress", `^WordPress(?: ([\d.]+))?`),
	match(catApp, "WordPress", KindAsset, `/wp-(?:content|includes)/`),
	header(catApp, "WordPress", "Link", `rel="https://api\.w\.org/"`),
	header(catApp, "WordPress", "X-Pingback", `/xmlrpc\.php`),
	generator(catApp, "Drupal", `^Drupal(?: ([\d.]+))?`),
	header(catApp, "Drupal", "X-Generator", `^Drupal(?: ([\d.]+))?`),
	header(catApp, "Drupal", "X-Drupal-Cache", ""),
	match(catApp, "Drupal", KindCookie, `^S?SESS[0-9a-f]{32}`),
	generator(catApp, "Joomla", `^Joomla!?(?: ([\d.]+))?`),
	generator(catApp, "TYPO3", `^TYPO3(?: CMS)?(?: ([\d.]+))?`),
	generator(catApp, "Ghost", `^Ghost(?: ([\d.]+))?`),
	generator(catApp, "MediaWiki", `^MediaWiki(?: ([\d.]+))?`),
	generator(catApp, "PrestaShop", `^PrestaShop`),
	match(catApp, "PrestaShop", KindCookie, `^PrestaShop-`),
	generator(catApp, "Discourse", `^Discourse(?: ([\d.]+))?`),
	header(catApp, "Discourse", "X-Discourse-Route", ""),
	generator(catApp, "Webflow", `^Webflow`),
	generator(catApp, "Wix", `^Wix\.com`),
	header(catApp, "Wix", "X-Wix-Request-Id", ""),
	header(catApp, "Shopify", "X-Shopid", ""),
	match(catApp, "Shopify", KindAsset, `//cdn\.shopify\.com/`),
	header(catApp, "Magento", "X-Magento-Vary", ""),
	header(catApp, "Magento", "X-Magento-Tags", ""),
	match(catApp, "Moodle", KindCookie, `^MoodleSession`),
	match(catApp, "Roundcube", KindCookie, `^roundcube_sessid$`),
	match(catApp, "phpMyAdmin", KindCookie, `^(?:phpMyAdmin|pma_lang)(?:_https)?$`),
	match(catApp, "phpMyAdmin", KindTitle, `^phpMyAdmin$`),
	match(catApp, "osTicket", KindCookie, `^OSTSESSID$`),
	match(catApp, "osTicket", KindTitle, `^osTicket\b`),
	match(catApp, "Zabbix", KindCookie, `^zbx_session$`),
	match(catApp, "Zabbix", KindTitle, `(?:^|: )Zabbix$`),
	match(catApp, "Keycloak", KindCookie, `^(?:KC_RESTART|KEYCLOAK_)`),
	match(catApp, "Keycloak", KindTitle, `^(?:Keycloak Admin|Welcome to Keycloak|Sign in to Keycloak)`),
	header(catApp, "Passbolt", "X-Gpgauth-Version", ""),
	match(catApp, "Passbolt", KindTitle, `^Passbolt \|`),
	match(catApp, "Argo CD", KindTitle, `^Argo CD$`),
	match(catApp, "Argo CD", KindCookie, `^argocd\.token`),
	match(catApp, "Grafana", KindTitle, `^Grafana$`),
	match(catApp, "Grafana", KindCookie, `^grafana_session`),
	header(catApp, "Jenkins", "X-Jenkins", `^([\d.]+)`),
	header(catApp, "GitLab", "X-Gitlab-Meta", ""),
	match(catApp, "GitLab", KindCookie, `^_gitlab_session$`),
	match(catApp, "Kibana", KindTitle, `^(?:Kibana|Elastic)$`),
	header(catApp, "Kibana", "Kbn-Name", ""),
	header(catApp, "Confluence", "X-Confluence-Request-Time", ""),
	match(catApp, "Jira", KindCookie, `^atlassian\.xsrf\.token$`),
	header(catApp, "Microsoft SharePoint", "Microsoftsharepointteamservices", `^([\d.]+)`),
	header(catApp, "Microsoft Exchange (OWA)", "X-Owa-Version", `^([\d.]+)`),
	header(catApp, "Microsoft Exchange (OWA)", "X-Feserver", ""),
	match(catApp, "Cisco ASA / AnyConnect", KindCookie, `^webvpn`),
	match(catApp, "FortiGate SSL VPN", KindCookie, `^SVPNCOOKIE$`),

	// JavaScript libraries and third-party services.
	match(catJS, "jQuery", KindAsset, `/jquery(?:[-.@/]v?(\d+\.\d+(?:\.\d+)?))?(?:/(?:dist/)?jquery)?(?:\.slim)?(?:\.min)?\.js`),
	match(catJS, "Bootstrap", KindAsset, `/bootstrap(?:[-@/]v?(\d+\.\d+\.\d+))?(?:/(?:dist/)?(?:js|css)/bootstrap)?(?:\.bundle)?(?:\.min)?\.(?:js|css)`),
	match(catJS, "Angular", KindBody, `\bng-version="([\d.]+)`),
	match(catJS, "React", KindBody, `\bdata-react(?:root|id)\b`),
	match(catJS, "Vue", KindBody, `\bdata-(?:v-app|server-rendered)\b`),
	match(catJS, "SvelteKit", KindBody, `\bdata-sveltekit-`),
	match(catService, "Google Tag Manager", KindAsset, `//www\.googletagmanager\.com/`),
	match(catService, "Google Analytics", KindAsset, `//(?:www|ssl)\.google-analytics\.com/`),
	match(catService, "reCAPTCHA", KindAsset, `/recaptcha/(?:api|enterprise)\.js`),
	match(catService, "hCaptcha", KindAsset, `//(?:js\.)?hcaptcha\.com/`),
	match(catService, "Cloudflare Turnstile", KindAsset, `//challenges\.cloudflare\.com/turnstile/`),
	match(catService, "Stripe", KindAsset, `//js\.stripe\.com/`),
}
