package gemini

import "github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"

var (
	geminiContentSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "role", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "parts", Kind: jsonfacts.KindArray})
	geminiPartSpec    = jsonfacts.NewSpec(
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "thought", Kind: jsonfacts.KindBool},
		jsonfacts.F{Name: "inlineData", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "inline_data", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "fileData", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "file_data", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "functionCall", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "function_call", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "functionResponse", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "function_response", Kind: jsonfacts.KindObject},
	)
	geminiBlobSpec     = jsonfacts.NewSpec(jsonfacts.F{Name: "mimeType", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "mime_type", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "data", Kind: jsonfacts.KindString})
	geminiFileDataSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "mimeType", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "fileUri", Kind: jsonfacts.KindString})

	geminiFunctionCallSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "name", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "args", Kind: jsonfacts.KindObject})
	geminiFunctionRespSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "id", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "name", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "response", Kind: jsonfacts.KindObject}, jsonfacts.F{Name: "parts", Kind: jsonfacts.KindArray})

	geminiToolSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "functionDeclarations", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "googleSearch", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "googleSearchRetrieval", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "urlContext", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "function_declarations", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "google_search", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "google_search_retrieval", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "url_context", Kind: jsonfacts.KindObject},
	)
	geminiGoogleSearchSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "searchTypes", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "excludeDomains", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "blockingConfidence", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "timeRangeFilter", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "search_types", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "exclude_domains", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "blocking_confidence", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "time_range_filter", Kind: jsonfacts.KindObject},
	)
	geminiFunctionDeclSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "description", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "parameters", Kind: jsonfacts.KindObject},
	)
)
