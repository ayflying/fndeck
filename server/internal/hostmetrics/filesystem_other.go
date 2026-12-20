//go:build !linux

package hostmetrics

func filesystem(string, map[string]any) string { return "" }
