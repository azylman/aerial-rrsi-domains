package config

// Config holds runtime settings for the Quill webhook relay daemon.
type Config struct {
	ListenAddr          string `yaml:"listen_addr"`
	MaxRetries          int    `yaml:"max_retries"`
	RetryBackoffSeconds int    `yaml:"retry_backoff_seconds"`
	SigningSecretEnv    string `yaml:"signing_secret_env"`
	StoragePath         string `yaml:"storage_path"`
}

// Default returns the built-in default configuration values.
func Default() Config {
	return Config{
		ListenAddr:          ":8090",
		MaxRetries:          5,
		RetryBackoffSeconds: 15,
		SigningSecretEnv:    "QUILL_SIGNING_SECRET",
		StoragePath:         "/var/lib/quill/queue.db",
	}
}
