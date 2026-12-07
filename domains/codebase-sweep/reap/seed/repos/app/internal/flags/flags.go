package flags

import "flag"

// LegacyFlagX binds the --feature-flag-x CLI flag.
func LegacyFlagX(fs *flag.FlagSet) *bool {
	return fs.Bool("feature-flag-x", false, "enable legacy feature X")
}
