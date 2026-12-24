package service

import "strings"

func cloudPlaybackOptions(values map[string]string) CloudPlaybackOptions {
	opts := CloudPlaybackOptions{PreferredMode: CloudPlaybackModeRedirectProxy}
	modeRaw := strings.TrimSpace(values[CloudPlaybackModeSettingKey])
	if mode := normalizeCloudPlaybackMode(modeRaw); mode != "" {
		opts.PreferredMode = mode
	}
	legacySTRM := strings.TrimSpace(values[STRMEnabledSettingKey])
	if modeRaw == "" && parseBoolSetting(legacySTRM, false) {
		opts.PreferredMode = CloudPlaybackModeSTRM
	}
	if raw := strings.TrimSpace(values[CloudPlaybackSTRMEnabledSettingKey]); raw != "" {
		opts.STRMEnabled = parseBoolSetting(raw, false)
	} else if legacySTRM != "" {
		opts.STRMEnabled = parseBoolSetting(legacySTRM, false)
	} else {
		opts.STRMEnabled = opts.PreferredMode == CloudPlaybackModeSTRM
	}
	opts.RedirectProxyEnabled = parseBoolSetting(values[CloudPlaybackRedirectEnabledSettingKey], true)
	switch {
	case !opts.STRMEnabled && !opts.RedirectProxyEnabled:
		opts.PreferredMode = ""
	case !opts.STRMEnabled:
		opts.PreferredMode = CloudPlaybackModeRedirectProxy
	case !opts.RedirectProxyEnabled:
		opts.PreferredMode = CloudPlaybackModeSTRM
	}
	return opts
}

func (opts CloudPlaybackOptions) allows(mode string) bool {
	switch normalizeCloudPlaybackMode(mode) {
	case CloudPlaybackModeSTRM:
		return opts.STRMEnabled
	case CloudPlaybackModeRedirectProxy:
		return opts.RedirectProxyEnabled
	default:
		return opts.STRMEnabled || opts.RedirectProxyEnabled
	}
}

func normalizeCloudPlaybackMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strm", "strmurl", "strm_url", "api_stream", "api-stream":
		return CloudPlaybackModeSTRM
	case "302", "proxy", "reverse_proxy", "redirect", "redirect_proxy", "302_proxy", "302-proxy", "cloud":
		return CloudPlaybackModeRedirectProxy
	default:
		return ""
	}
}
