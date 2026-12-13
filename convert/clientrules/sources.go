// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

const (
	claudeCodeRepo     = "npm:@anthropic-ai/claude-code-linux-x64@2.1.322"
	claudeCodeFile     = "package/claude#js-payload-offset"
	anthropicTSSDK     = "github.com/anthropics/anthropic-sdk-typescript@590783078c"
	anthropicGoSDK     = "github.com/anthropics/anthropic-sdk-go@eba55420ed"
	claudeAgentPySDK   = "github.com/anthropics/claude-agent-sdk-python@3cf3446b0f"
	codexRepo          = "github.com/openai/codex@c0cc9fc820"
	openaiAgentsPyRepo = "github.com/openai/openai-agents-python@64fbde5d02"
	opencodeRepo       = "github.com/sst/opencode@3d308eae2e"
	crushRepo          = "github.com/charmbracelet/crush@3e67f10e3c"
	fantasyRepo        = "github.com/charmbracelet/fantasy@f933734f40"
	litellmRepo        = "github.com/BerriAI/litellm@61409275c8"
	clineRepo          = "github.com/cline/cline@50e77bc1e8"
	kilocodeRepo       = "github.com/Kilo-Org/kilocode@54de37a85d"
	openhandsSDKRepo   = "github.com/OpenHands/software-agent-sdk@6945357a3d"
	copilotCLIRepo     = "github.com/github/copilot-cli@16e78633fb"
	zedRepo            = "github.com/zed-industries/zed@6ceb6fee87"
	piRepo             = "github.com/badlogic/pi-mono@435ad6c6f5"
	gooseRepo          = "github.com/block/goose@30e2647b8d"
	rooRepo            = "github.com/RooCodeInc/Roo-Code@b867ec9145"
	continueRepo       = "github.com/continuedev/continue@5522c6f44c"
	qwenRepo           = "github.com/QwenLM/qwen-code@307c80e5f4"
	geminiCLIRepo      = "github.com/google-gemini/gemini-cli@aeb6c04b09"
	pythonGenAI        = "github.com/googleapis/python-genai@6f6dc5dcf4"
	jsGenAI            = "github.com/googleapis/js-genai@3a4907ddbd"
	goGenAI            = "github.com/googleapis/go-genai@9517de6ac4"
	langchainRepo      = "github.com/langchain-ai/langchain@771d11ba65"
	llamaIndexRepo     = "github.com/run-llama/llama_index@baeabbfe26"
	pydanticAIRepo     = "github.com/pydantic/pydantic-ai@8977ff9f09"
	aiSDKRepo          = "github.com/vercel/ai@be51c73"
)

func source(client, repo, location, reads string) Source {
	version := repo
	for i := len(repo) - 1; i >= 0; i-- {
		if repo[i] == '@' {
			version = repo[i+1:]
			break
		}
	}
	return Source{Client: client, Version: version, Location: repo + " " + location, Reads: reads}
}

func claudeCode(offset, reads string) Source {
	return source("Claude Code", claudeCodeRepo, claudeCodeFile+":"+offset, reads)
}

func anthropicTS(location, reads string) Source {
	return source("Anthropic TypeScript SDK", anthropicTSSDK, location, reads)
}
func anthropicGo(location, reads string) Source {
	return source("Anthropic Go SDK", anthropicGoSDK, location, reads)
}
func claudeAgentPy(location, reads string) Source {
	return source("Claude Agent SDK (Python)", claudeAgentPySDK, location, reads)
}
func codex(location, reads string) Source { return source("Codex", codexRepo, location, reads) }
func openaiAgentsPy(location, reads string) Source {
	return source("OpenAI Agents SDK (Python)", openaiAgentsPyRepo, location, reads)
}
func opencode(location, reads string) Source {
	return source("opencode", opencodeRepo, location, reads)
}
func crush(location, reads string) Source { return source("Crush", crushRepo, location, reads) }
func fantasy(location, reads string) Source {
	return source("Crush (Fantasy)", fantasyRepo, location, reads)
}
func aiderLiteLLM(location, reads string) Source {
	return source("Aider (LiteLLM)", litellmRepo, location, reads)
}
func cline(location, reads string) Source { return source("Cline", clineRepo, location, reads) }
func kilocode(location, reads string) Source {
	return source("Kilo Code", kilocodeRepo, location, reads)
}
func openhands(location, reads string) Source {
	return source("OpenHands", openhandsSDKRepo, location, reads)
}
func copilotCLI(location, reads string) Source {
	return source("GitHub Copilot CLI", copilotCLIRepo, location, reads)
}
func zed(location, reads string) Source   { return source("Zed", zedRepo, location, reads) }
func pi(location, reads string) Source    { return source("pi", piRepo, location, reads) }
func goose(location, reads string) Source { return source("Goose", gooseRepo, location, reads) }
func roo(location, reads string) Source   { return source("Roo Code", rooRepo, location, reads) }
func continueDev(location, reads string) Source {
	return source("Continue", continueRepo, location, reads)
}
func qwen(location, reads string) Source { return source("Qwen Code", qwenRepo, location, reads) }
func geminiCLI(location, reads string) Source {
	return source("Gemini CLI", geminiCLIRepo, location, reads)
}
func genaiPython(location, reads string) Source {
	return source("google-genai Python SDK", pythonGenAI, location, reads)
}
func genaiJS(location, reads string) Source {
	return source("google-genai JavaScript SDK", jsGenAI, location, reads)
}
func genaiGo(location, reads string) Source {
	return source("google-genai Go SDK", goGenAI, location, reads)
}
func langchain(location, reads string) Source {
	return source("LangChain", langchainRepo, location, reads)
}
func llamaIndex(location, reads string) Source {
	return source("LlamaIndex", llamaIndexRepo, location, reads)
}
func pydanticAI(location, reads string) Source {
	return source("Pydantic AI", pydanticAIRepo, location, reads)
}
func aiSDK(location, reads string) Source {
	return source("Vercel AI SDK", aiSDKRepo, location, reads)
}

const (
	piAnthropic          = "packages/ai/src/api/anthropic-messages.ts"
	piChat               = "packages/ai/src/api/openai-completions.ts"
	piResponses          = "packages/ai/src/api/openai-responses-shared.ts"
	piRetry              = "packages/ai/src/utils/provider-retry.ts"
	zedAnthropic         = "crates/anthropic/src/anthropic.rs"
	zedAnthropicMap      = "crates/anthropic/src/completion.rs"
	zedChat              = "crates/language_model_core/src/chat_completion.rs"
	zedOpenAI            = "crates/open_ai/src/open_ai.rs"
	zedResponses         = "crates/open_ai/src/responses.rs"
	zedResponsesMap      = "crates/open_ai/src/completion.rs"
	zedGoogle            = "crates/google_ai/src/google_ai.rs"
	zedGoogleMap         = "crates/google_ai/src/completion.rs"
	gooseOpenAI          = "crates/goose-provider-types/src/formats/openai.rs"
	codexSSE             = "codex-rs/codex-api/src/sse/responses.rs"
	codexModels          = "codex-rs/protocol/src/models.rs"
	qwenAnthropic        = "packages/core/src/core/anthropicContentGenerator/anthropicContentGenerator.ts"
	qwenChatConvert      = "packages/core/src/core/openaiContentGenerator/converter.ts"
	qwenToolParser       = "packages/core/src/core/openaiContentGenerator/streamingToolCallParser.ts"
	continueStream       = "packages/fetch/src/stream.ts"
	continueConvert      = "core/llm/openaiTypeConverters.ts"
	rooContextErrors     = "src/core/context/context-management/context-error-handling.ts"
	opencodeInteractions = "packages/ai/src/protocols/google-interactions.ts"
	opencodeChat         = "packages/ai/src/protocols/openai-chat.ts"
	opencodeResponses    = "packages/ai/src/protocols/open-responses.ts"
	aiSDKCompatChat      = "packages/openai-compatible/src/chat/openai-compatible-chat-language-model.ts"
)

func sseEvents(docs ...string) string {
	var b []byte
	for _, d := range docs {
		b = append(b, "event: "...)
		b = append(b, jsonType(d)...)
		b = append(b, "\ndata: "...)
		b = append(b, d...)
		b = append(b, "\n\n"...)
	}
	return string(b)
}

func sseData(docs ...string) string {
	var b []byte
	for _, d := range docs {
		b = append(b, "data: "...)
		b = append(b, d...)
		b = append(b, "\n\n"...)
	}
	return string(b)
}
