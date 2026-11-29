package service

import (
	"net/url"

	"strings"
)

// imageCacheKeyURL ignores credential query parameters when hashing cached artwork.
func imageCacheKeyURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw
	}
	q := u.Query()
	dropped := false
	for key := range q {
		switch strings.ToLower(key) {
		case "api_key", "apikey", "x-emby-token", "x-mediabrowser-token":
			q.Del(key)
			dropped = true
		}
	}
	if !dropped {
		return raw
	}
	u.RawQuery = q.Encode()
	return u.String()
}
