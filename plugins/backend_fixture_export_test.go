package plugins

// Only linked into the plugins test binary. The browser fixture exercises the
// real host registrar and guest; the upstream exchange itself stays in memory.
var FixtureUpstream = &upstreamRequest
