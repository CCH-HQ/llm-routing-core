package canonical

type TokenCountRequest struct {
	Texts        []ContentBlock
	Model        string
	EndpointHint string
	Extras       Extras
}
