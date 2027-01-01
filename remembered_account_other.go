//go:build !windows

package main

func newCredentialStore(string) credentialStore { return nil }
