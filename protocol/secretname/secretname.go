package secretname

import "strings"

var Markers = []string{"password", "secret", "token", "api_key"}

var describing = map[string]bool{"type": true, "kind": true, "name": true, "label": true, "count": true, "url": true, "uri": true, "said": true}

var hitLists = map[string]bool{"hits": true, "places": true}

var countedTokens = map[string]bool{"audio": true, "budget": true, "completion": true, "image": true, "input": true, "max": true, "min": true, "num": true, "output": true, "prediction": true, "prompt": true, "reasoning": true, "text": true, "thinking": true, "total": true}

func Sensitive(name string) bool {
	if name == "" || strings.ContainsFunc(name, outsideNames) {
		return false
	}
	words := Words(name)
	if n := len(words); n > 1 && (describing[words[n-1]] || hitLists[words[n-1]] || countsTokens(words)) {
		return false
	}
	return holdsMarker(strings.ToLower(name))
}

func Describing(words []string) bool {
	return len(words) > 0 && describing[words[len(words)-1]]
}

func Words(name string) []string {
	var words []string
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			words = append(words, strings.ToLower(word.String()))
			word.Reset()
		}
	}
	prev := rune(0)
	for _, c := range name {
		switch {
		case c == '_' || c == '-':
			flush()
		case c >= 'A' && c <= 'Z' && prev >= 'a' && prev <= 'z':
			flush()
			word.WriteRune(c)
		default:
			word.WriteRune(c)
		}
		prev = c
	}
	flush()
	return words
}

func holdsMarker(text string) bool {
	for _, m := range Markers {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

func countsTokens(words []string) bool {
	n := len(words)
	return words[n-1] == "tokens" && countedTokens[words[n-2]] && !holdsMarker(strings.Join(words[:n-1], "_"))
}

func outsideNames(c rune) bool {
	return !(c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}
