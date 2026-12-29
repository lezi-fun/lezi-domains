//go:build integration_fixture

package plugins

// FixtureUpstreamTransport exists only in explicitly tagged local integration
// builds. Normal server builds cannot override provider transport.
var FixtureUpstreamTransport = &upstreamRequest
