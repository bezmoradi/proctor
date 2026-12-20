package urlport

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const maxPort = 65535

func Check(u *url.URL) error {
	host := u.Host
	if i := strings.LastIndexByte(host, ']'); i >= 0 {
		host = host[i+1:]
	}
	i := strings.LastIndexByte(host, ':')
	if i < 0 {
		return nil
	}
	port := host[i+1:]
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > maxPort {
		return fmt.Errorf("port %q: give a port from 1 to %d, or leave it out for the scheme's own", port, maxPort)
	}
	return nil
}
