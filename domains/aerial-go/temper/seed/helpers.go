package main

import (
	"fmt"
	"net/url"
	"strings"
)

func validateLinkInput(code, rawURL string) error {
	if strings.TrimSpace(code) == "" {
		return fmt.Errorf("code is required")
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid target_url: %q", rawURL)
	}
	return nil
}
