package secretcut

import "strings"

func Begun(cutText string, longest int, begins func(part string) bool) int {
	for n := min(longest-1, len(cutText)); n > 0; n-- {
		if begins(cutText[len(cutText)-n:]) {
			return n
		}
	}
	return 0
}

func Trim(cutText string, secrets ...string) string {
	longest := 0
	for _, secret := range secrets {
		longest = max(longest, len(secret))
	}
	begun := Begun(cutText, longest, func(part string) bool {
		for _, secret := range secrets {
			if len(part) < len(secret) && strings.HasPrefix(secret, part) {
				return true
			}
		}
		return false
	})
	return cutText[:len(cutText)-begun]
}
