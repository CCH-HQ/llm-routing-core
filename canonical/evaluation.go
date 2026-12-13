package canonical

import "github.com/CCH-HQ/llm-routing-core/canonical/composite"

type EvaluationRequest = composite.DecisionRequest

type EvaluationResult struct {
	Body    []byte
	Format  string
	Model   string
	Request *composite.DecisionRequest
	Result  *composite.DecisionResponse
}

const (
	EvaluationFormatDecisions      = "openai_decisions"
	EvaluationFormatSystemOne      = "typesafe_systemone"
	EvaluationFormatGoogle         = "google_decisions"
	EvaluationFormatCloudflareClef = "cloudflare_clef"
	EvaluationFormatProjected      = "projected"
)
