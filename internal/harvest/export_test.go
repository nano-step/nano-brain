package harvest

// SetSummarizerForTest lets the external test package attach a summarizer to a
// discovery harvester, as the Runner does in production.
func (h *ClaudeCodeDiscoveryHarvester) SetSummarizerForTest(s SessionSummarizer) { h.setSummarizer(s) }
