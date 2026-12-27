//go:build !fips

package snmppolicy

// refusals is empty: the ordinary build refuses nothing.
var refusals map[string]map[string]string
