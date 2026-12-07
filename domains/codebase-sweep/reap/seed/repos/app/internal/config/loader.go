package config

// AppConfig holds runtime configuration loaded from config.yaml.
type AppConfig struct {
	TimeoutMS           int `yaml:"timeout_ms"`
	DeprecatedTimeoutMS int `yaml:"deprecated_timeout_ms"`
}
