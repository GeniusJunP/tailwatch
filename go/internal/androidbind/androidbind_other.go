//go:build !android

package androidbind

// UpdateDefaultRoute is a no-op outside Android.
func UpdateDefaultRoute(ifName, gateway string) {}
