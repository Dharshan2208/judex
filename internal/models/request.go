package models

var SupportedLanguages = map[string]struct{}{
	"python": {},
	"c":      {},
	"cpp":    {},
	"go":     {},
	"java":   {},
}

func IsSupportedLanguage(lang string) bool {
	_, ok := SupportedLanguages[lang]
	return ok
}

type RunRequest struct {
	Language string `json:"language"`
	Code     string `json:"code"`
}

type RunResponse struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Status string `json:"status"`

	Language      string `json:"language"`
	ExecutionTime int64  `json:"execution_time_ms"`
}
