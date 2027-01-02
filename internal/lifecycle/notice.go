package lifecycle

import "time"

type Notice struct {
	Waiting func()
	Over    func(time.Duration)
}
