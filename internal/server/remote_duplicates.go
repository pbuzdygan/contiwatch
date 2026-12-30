package server

import (
	"fmt"
	"net/url"
	"strings"

	"contiwatch/internal/config"
)

// Compare configured HTTP endpoints without calling the agent or resolving DNS.
type remoteEndpoint struct {
	scheme string
	host   string
	port   string
	path   string
	query  string
}

func remoteEndpointKey(raw string) (remoteEndpoint, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return remoteEndpoint{}, false
	}
	host, zone, hasZone := strings.Cut(u.Hostname(), "%")
	host = strings.ToLower(host)
	if hasZone {
		host += "%" + zone
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return remoteEndpoint{
		scheme: u.Scheme, host: host, port: port,
		path: strings.TrimRight(u.EscapedPath(), "/"), query: u.RawQuery,
	}, true
}

func findRemoteEndpointConflict(remotes []config.RemoteServer, input, previous config.RemoteServer, editing bool) string {
	key, ok := remoteEndpointKey(input.URL)
	if !ok {
		return ""
	}
	if editing {
		old, valid := remoteEndpointKey(previous.URL)
		if valid && old == key {
			// Allow maintenance and other edits to a legacy duplicate without
			// introducing another record for its endpoint.
			return ""
		}
	}
	for _, remote := range remotes {
		if editing && strings.EqualFold(remote.Name, previous.Name) {
			continue
		}
		if other, ok := remoteEndpointKey(remote.URL); ok && other == key {
			return remote.Name
		}
	}
	return ""
}

// The first configured entry owns the endpoint, including its maintenance
// setting. A duplicate cannot re-enable scanning for a paused primary entry.
func remoteServerDuplicates(remotes []config.RemoteServer) map[string]string {
	first := make(map[remoteEndpoint]string, len(remotes))
	duplicates := make(map[string]string)
	for _, remote := range remotes {
		key, ok := remoteEndpointKey(remote.URL)
		if !ok {
			continue
		}
		if primary, exists := first[key]; exists {
			duplicates[remote.Name] = primary
			continue
		}
		first[key] = remote.Name
	}
	return duplicates
}

func duplicateRemoteScanError(primary string) error {
	return fmt.Errorf("duplicate agent address. Run the scan using server %q", primary)
}
