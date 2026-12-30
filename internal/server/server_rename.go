package server

import (
	"errors"
	"maps"
	"strings"

	"contiwatch/internal/config"
)

var errStackStorageClaimed = errors.New("server name refers to stack storage assigned to another server")

func stackStorageKey(cfg config.Config, serverName string) string {
	if key := cfg.StackStorageKeys[serverName]; key != "" {
		return key
	}
	return serverName
}

func stackStorageClaimed(cfg config.Config, key, serverName string) bool {
	for owner, storage := range cfg.StackStorageKeys {
		if storage == key && owner != serverName {
			return true
		}
	}
	return false
}

func resolveStackStorageKey(cfg config.Config, serverName string) (string, error) {
	if remote, ok := findRemoteServer(cfg.RemoteServers, serverName); ok {
		serverName = remote.Name
	} else if local, ok := findLocalServer(cfg.LocalServers, serverName); ok {
		serverName = local.Name
	}
	key := stackStorageKey(cfg, serverName)
	if err := validateStackSegment(key, "server"); err != nil {
		return "", err
	}
	if stackStorageClaimed(cfg, key, serverName) {
		return "", errStackStorageClaimed
	}
	return key, nil
}

// Keep the directory that owns the existing stacks when only the server name
// changes. The mapping and server configuration are saved in the same file.
func serverStackStorageChange(cfg config.Config, previous, name string, list func(string) ([]stackSummary, error)) (map[string]string, error) {
	if previous == name && validateStackSegment(stackStorageKey(cfg, previous), "server") == nil {
		return cfg.StackStorageKeys, nil
	}
	keys := maps.Clone(cfg.StackStorageKeys)
	if keys == nil {
		keys = make(map[string]string)
	}
	if previous == "" {
		if validateStackSegment(name, "server") != nil || stackStorageClaimed(cfg, name, name) {
			id, err := newStackJobID()
			if err != nil {
				return nil, err
			}
			keys[name] = "server-" + id
		}
		return keys, nil
	}
	key := stackStorageKey(cfg, previous)
	if validateStackSegment(key, "server") != nil {
		id, err := newStackJobID()
		if err != nil {
			return nil, err
		}
		key = "server-" + id
	}
	destination := stackStorageKey(cfg, name)
	if destination != key && validateStackSegment(destination, "server") == nil && !stackStorageClaimed(cfg, destination, name) {
		stacks, err := list(destination)
		if err != nil {
			return nil, err
		}
		if len(stacks) != 0 {
			return nil, errors.New("the new server name has saved stacks of its own")
		}
	}
	delete(keys, previous)
	if name != key {
		keys[name] = key
	} else {
		delete(keys, name)
	}
	return keys, nil
}

func replaceNamedServer[T any](items []T, previous string, input T, nameOf func(T) string) []T {
	next := append([]T(nil), items...)
	for i, item := range next {
		if strings.EqualFold(nameOf(item), previous) {
			next[i] = input
			return next
		}
	}
	return append(next, input)
}
