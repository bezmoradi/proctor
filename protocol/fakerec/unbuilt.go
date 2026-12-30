package fakerec

const UnbuiltPath = "/__proctor/unbuilt"

type UnbuiltAnswer struct {
	Seq    uint64 `json:"seq"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Route  string `json:"route"`
	Why    string `json:"why"`
}

type UnbuiltReport struct {
	LastSeq *uint64        `json:"last_seq"`
	First   *UnbuiltAnswer `json:"first"`
}
