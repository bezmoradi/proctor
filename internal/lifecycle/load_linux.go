package lifecycle

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func LoadAverage() (float64, error) {
	const file = "/proc/loadavg"
	text, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	lastMinute, _, _ := strings.Cut(string(text), " ")
	load, err := strconv.ParseFloat(lastMinute, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", file, err)
	}
	return load, nil
}
