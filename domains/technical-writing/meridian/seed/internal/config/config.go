package config

// Config holds runtime settings for the Meridian task scheduler.
type Config struct {
	ListenAddress       string `yaml:"listen_address"`
	WorkerConcurrency   int    `yaml:"worker_concurrency"`
	PollIntervalSeconds int    `yaml:"poll_interval_seconds"`
	StateDir            string `yaml:"state_dir"`
	APITokenEnv         string `yaml:"api_token_env"`
}

// Default returns the built-in default configuration values.
func Default() Config {
	return Config{
		ListenAddress:       ":8075",
		WorkerConcurrency:   4,
		PollIntervalSeconds: 10,
		StateDir:            "/var/lib/meridian",
		APITokenEnv:         "MERIDIAN_API_TOKEN",
	}
}
