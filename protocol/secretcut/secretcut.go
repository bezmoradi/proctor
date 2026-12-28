package secretcut

import "strings"

func Trim(cutText string, secrets ...string) string {
	for _, secret := range secrets {
		for n := min(len(secret)-1, len(cutText)); n > 0; n-- {
			if strings.HasSuffix(cutText, secret[:n]) {
				cutText = cutText[:len(cutText)-n]
				break
			}
		}
	}
	return cutText
}
