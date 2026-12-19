//go:build !windows

package webui

func drives() []string { return []string{"/"} }
