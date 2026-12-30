//go:build !windows

package native

func quickLogStamp(_ string) string { return "" }
