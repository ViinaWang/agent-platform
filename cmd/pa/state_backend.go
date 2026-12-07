package main

import "errors"

const sqliteMarkerPrefix = "pa-sqlite-demo-v1:"

func (a workspaceArgs) statePrefix() (string, error) {
	switch a.backend {
	case "", "files":
		return markerPrefix, nil
	case "sqlite":
		return sqliteMarkerPrefix, nil
	default:
		return "", errors.New("invalid state backend; use files or sqlite")
	}
}
