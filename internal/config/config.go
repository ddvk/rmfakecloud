package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ddvk/rmfakecloud/internal/email"
	log "github.com/sirupsen/logrus"
	"golang.org/x/crypto/pbkdf2"
)

const (
	// DefaultPort the default port
	DefaultPort = "3000"
	// DefaultDataDir default folder for storage
	DefaultDataDir = "data"

	// ReadStorageExpirationInMinutes time the token is valid
	ReadStorageExpirationInMinutes = 5
	// WriteStorageExpirationInMinutes time the token is valid
	WriteStorageExpirationInMinutes = 5

	// DefaultHost fake url
	DefaultHost = "local.appspot.com"

	// EnvLogLevel environment variable for the log level
	EnvLogLevel = "LOGLEVEL"
	// EnvLogFormat type of log format
	EnvLogFormat = "LOGFORMAT"
	// envDataDir
	envDataDir = "DATADIR"
	envPort    = "PORT"
	// EnvStorageURL the external name of the service
	EnvStorageURL = "STORAGE_URL"
	// envTLSCert the path of the cert file
	envTLSCert = "TLS_CERT"
	// envTLSKey the path of the private key
	envTLSKey = "TLS_KEY"

	// auth
	envJWTSecretKey     = "JWT_SECRET_KEY"
	envRegistrationOpen = "OPEN_REGISTRATION"

	// envSMTPServer the mail server
	envSMTPServer = "RM_SMTP_SERVER"
	// envSMTPUsername the username for the mail server
	envSMTPUsername = "RM_SMTP_USERNAME"
	// envSMTPPassword pass
	envSMTPPassword = "RM_SMTP_PASSWORD"
	// envSMTPHelo custom helo
	envSMTPHelo = "RM_SMTP_HELO"
	// no tls, for local smtp mocking etc
	envSMTPNoTLS = "RM_SMTP_NOTLS"
	// use starttls when notls was used
	envSMTPStartTLS = "RM_SMTP_STARTTLS"
	// envSMTPInsecureTLS dont check cert (bad)
	envSMTPInsecureTLS = "RM_SMTP_INSECURE_TLS"
	// envSMTPFrom custom from address
	envSMTPFrom = "RM_SMTP_FROM"

	// envHwrApplicationKey the myScript application key
	envHwrApplicationKey = "RMAPI_HWR_APPLICATIONKEY"
	// envHwrHmac myScript hmac key
	envHwrHmac = "RMAPI_HWR_HMAC"
	// envHwrLangOverride override the language specified in myScript requests
	envHwrLangOverride = "RMAPI_HWR_LANG_OVERRIDE"
	envHwrHost         = "RMAPI_HWR_HOST"
	// EnvLogFile log file to use
	EnvLogFile     = "RM_LOGFILE"
	envHTTPSCookie = "RM_HTTPS_COOKIE"
	envTrustProxy  = "RM_TRUST_PROXY"

	envMQTTPort          = "MQTT_PORT"
	envICEServers        = "ICE_SERVERS"
	envHashSchemaVersion = "HASH_SCHEMA_VERSION"
)

// Config config
type Config struct {
	Port              string
	StorageURL        string
	//only https
	CloudHost         string
	DataDir           string
	RegistrationOpen  bool
	CreateFirstUser   bool
	JWTSecretKey      []byte
	JWTRandom         bool
	Certificate       tls.Certificate
	SMTPConfig        *email.SMTPConfig
	LogFile           string
	HWRApplicationKey string
	HWRHmac           string
	HWRLangOverride   string
	HWRHost           string
	HTTPSCookie       bool
	TrustProxy        bool
	MQTTPort          string
	ICEServers        []interface{}
	HashSchemaVersion string
}

// Verify verify
func (cfg *Config) Verify() {
	if cfg.JWTRandom {
		log.Warn("The authentication will fail the next time you start the server!")
		log.Warnf("%s was not set! An auto-generated key was printed to stderr", envJWTSecretKey)
		fmt.Fprintf(os.Stderr, "%s=%X\n", envJWTSecretKey, cfg.JWTSecretKey)
	}

	if !cfg.HTTPSCookie {
		log.Warnln(envHTTPSCookie + " is not set, use only when not using https!")
	}

	if cfg.SMTPConfig == nil {
		log.Warnln("smtp not configured, no emails will be sent")
	}

	if cfg.HWRApplicationKey == "" {
		log.Info("if you want HWR, provide the myScript applicationKey in: " + envHwrApplicationKey)
	}
	if cfg.HWRHmac == "" {
		log.Info("provide the myScript hmac in: " + envHwrHmac)
	}

	if cfg.Certificate.Certificate == nil {
		log.Info("For HTTPS, provide " + envTLSCert + " and " + envTLSKey)
	} else {
		log.Info("MQTT will use provided TLS certificate")
	}

	if len(cfg.ICEServers) > 0 {
		log.Infof("WebRTC configured with %d ICE server(s)", len(cfg.ICEServers))
	} else {
		log.Info("No ICE servers configured - screenshare will only work on local networks")
	}
}

// FromEnv config from environment values
func FromEnv() *Config {
	var err error
	var dataDir string
	data := os.Getenv(envDataDir)
	if data != "" {
		dataDir = data
	} else {
		dataDir, err = filepath.Abs(DefaultDataDir)
		if err != nil {
			log.Fatal("DataDir: ", err)
		}
	}

	port := os.Getenv(envPort)
	if port == "" {
		port = DefaultPort
	}

	jwtGenerated := false
	jwtSecretKey := []byte(os.Getenv(envJWTSecretKey))
	if len(jwtSecretKey) == 0 {
		jwtSecretKey = make([]byte, 32)
		_, err := rand.Read(jwtSecretKey)
		if err != nil {
			log.Fatal(err)
		}
		jwtGenerated = true
	}
	dk := pbkdf2.Key(jwtSecretKey, []byte("todo some salt"), 10000, 32, sha256.New)

	var cert tls.Certificate
	certPath := os.Getenv(envTLSCert)
	keyPath := os.Getenv(envTLSKey)
	if certPath != "" && keyPath != "" {

		cert, err = tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			log.Fatal("unable to load certificate:", err)
		}
	}
	openRegistration, _ := strconv.ParseBool(os.Getenv(envRegistrationOpen))
	httpsCookie, _ := strconv.ParseBool(os.Getenv(envHTTPSCookie))

	cloudHost := DefaultHost
	uploadURL := os.Getenv(EnvStorageURL)
	if uploadURL == "" {
		//it will go through the local proxy
		uploadURL = "https://" + DefaultHost
	} else {
		u, err := url.Parse(uploadURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			log.Fatalf("%s '%s' cannot be parsed, or missing scheme (http|https) %v", EnvStorageURL, uploadURL, err)
		}
		if u.Port() != "" {
			log.Warn(EnvStorageURL, " >= 3.15 doesnt support :port, only https, sync will fail!")
		}
		if u.Scheme != "https" {
			log.Warn(EnvStorageURL, " >= 3.15 only https is supported, sync fill fail!")
		}
		cloudHost = u.Host
	}

	// smtp
	var smtpCfg *email.SMTPConfig
	servername := os.Getenv(envSMTPServer)

	if servername != "" {
		inSecureTLS, _ := strconv.ParseBool(os.Getenv(envSMTPInsecureTLS))
		noTLS, _ := strconv.ParseBool(os.Getenv(envSMTPNoTLS))
		startTLS, _ := strconv.ParseBool(os.Getenv(envSMTPStartTLS))
		smtpCfg = &email.SMTPConfig{
			Server:      servername,
			Username:    os.Getenv(envSMTPUsername),
			Password:    os.Getenv(envSMTPPassword),
			Helo:        os.Getenv(envSMTPHelo),
			NoTLS:       noTLS,
			StartTLS:    startTLS,
			InsecureTLS: inSecureTLS,
		}
		fromOverride := os.Getenv(envSMTPFrom)
		if fromOverride != "" {
			fromAddress, err := mail.ParseAddress(os.Getenv(envSMTPFrom))
			if err != nil {
				log.Warn(envSMTPFrom, " can't parse address: ", fromAddress, err)
			} else {
				smtpCfg.FromOverride = fromAddress
			}
		}
	}

	trustProxy, _ := strconv.ParseBool(os.Getenv(envTrustProxy))

	mqttPort := os.Getenv(envMQTTPort)
	if mqttPort == "" {
		mqttPort = "8883"
	}

	var iceServers []interface{}
	iceServersJSON := os.Getenv(envICEServers)
	if iceServersJSON != "" {
		err := json.Unmarshal([]byte(iceServersJSON), &iceServers)
		if err != nil {
			log.Warnf("Failed to parse %s: %v", envICEServers, err)
			iceServers = nil
		}
	}
	if len(iceServers) == 0 {
		iceServers = []interface{}{
			map[string]string{"url": "stun:stun.l.google.com:19302", "username": "", "credential": ""},
		}
	}
	iceServers = normalizeICEServers(iceServers)

	hashSchemaVersion := os.Getenv(envHashSchemaVersion)
	if hashSchemaVersion == "" {
		hashSchemaVersion = "3"
	} else if hashSchemaVersion != "3" && hashSchemaVersion != "4" {
		log.Fatalf("%s must be either '3' or '4', got: %s", envHashSchemaVersion, hashSchemaVersion)
	}

	cfg := Config{
		Port:              port,
		StorageURL:        uploadURL,
		CloudHost:         cloudHost,
		DataDir:           dataDir,
		JWTSecretKey:      dk,
		JWTRandom:         jwtGenerated,
		Certificate:       cert,
		RegistrationOpen:  openRegistration,
		SMTPConfig:        smtpCfg,
		HWRApplicationKey: os.Getenv(envHwrApplicationKey),
		HWRHmac:           os.Getenv(envHwrHmac),
		HWRLangOverride:   os.Getenv(envHwrLangOverride),
		HWRHost:           os.Getenv(envHwrHost),
		HTTPSCookie:       httpsCookie,
		TrustProxy:        trustProxy,
		MQTTPort:          mqttPort,
		ICEServers:        iceServers,
		HashSchemaVersion: hashSchemaVersion,
	}
	return &cfg
}

// normalizeICEServers expands "urls" arrays into singular "url" entries; xochitl rejects anything else
func normalizeICEServers(servers []interface{}) []interface{} {
	normalized := make([]interface{}, 0, len(servers))
	for _, s := range servers {
		m, ok := toStringMap(s)
		if !ok {
			normalized = append(normalized, s)
			continue
		}
		_, hasURL := m["url"]
		_, hasURLs := m["urls"]
		urls := collectICEURLs(m)
		if len(urls) == 0 {
			if !hasURL && !hasURLs {
				normalized = append(normalized, s)
			}
			continue
		}
		for _, u := range urls {
			entry := map[string]interface{}{"url": u}
			for k, v := range m {
				if k == "url" || k == "urls" {
					continue
				}
				entry[k] = v
			}
			normalized = append(normalized, entry)
		}
	}
	return normalized
}

func toStringMap(v interface{}) (map[string]interface{}, bool) {
	switch t := v.(type) {
	case map[string]interface{}:
		return t, true
	case map[string]string:
		m := make(map[string]interface{}, len(t))
		for k, val := range t {
			m[k] = val
		}
		return m, true
	default:
		return nil, false
	}
}

func collectICEURLs(m map[string]interface{}) []string {
	var urls []string
	add := func(v interface{}) {
		switch t := v.(type) {
		case string:
			if t != "" {
				urls = append(urls, t)
			}
		case []interface{}:
			for _, item := range t {
				if str, ok := item.(string); ok && str != "" {
					urls = append(urls, str)
				}
			}
		}
	}
	add(m["url"])
	add(m["urls"])
	return urls
}

// EnvVars env vars usage
func EnvVars() string {
	return fmt.Sprintf(`
Environment Variables:

General:
	%s	Secret for signing JWT tokens
	%s	Url the tablet can resolve (default: %s)
			needs to be set to the hostname or proxy if behind a proxy
			especially if you want other tools to work (eg rmapi)

	%s	Log verbosity level (debug, info, warn) (default: info)
	%s	Log format: json (default: text)
	%s		Port (default: %s)
	%s		Local storage folder (default: %s)
	%s	Path to the server certificate.
	%s		Path to the server certificate key.
	%s	Write logs to file
	%s Send auth cookie only via https
	%s	Trust the proxy for X-Forwarded-For/X-Real-IP (set only if behind a proxy)
	%s	Hash tree schema version: "3" or "4" (default: 3)

MQTT (for screenshare):
	%s	MQTT TCP port (default: 8883)
	%s	ICE servers for WebRTC (JSON array format)
			Example: [{"urls":["stun:stun.l.google.com:19302"]}]
			With auth: [{"urls":["turn:server:port"],"username":"user","credential":"pass"}]

Emails, smtp:
	%s
	%s
	%s
	%s	no tls/plaintext, for testing or something
	%s	don't check the server certificate (not recommended)
	%s	custom HELO (if your email server needs it)
	%s	override the email's From:

myScript hwr (needs a developer account):
	%s
	%s
	%s      override the language specified in myScript requests
	%s      custom myScript host URL (default: https://cloud.myscript.com)
`,
		envJWTSecretKey,
		EnvStorageURL,
		DefaultHost,
		EnvLogLevel,
		EnvLogFormat,
		envPort,
		DefaultPort,
		envDataDir,
		DefaultDataDir,
		envTLSCert,
		envTLSKey,
		EnvLogFile,
		envHTTPSCookie,
		envTrustProxy,
		envHashSchemaVersion,

		envMQTTPort,
		envICEServers,

		envSMTPServer,
		envSMTPUsername,
		envSMTPPassword,
		envSMTPNoTLS,
		envSMTPInsecureTLS,
		envSMTPHelo,
		envSMTPFrom,

		envHwrApplicationKey,
		envHwrHmac,
		envHwrLangOverride,
		envHwrHost,
	)
}
