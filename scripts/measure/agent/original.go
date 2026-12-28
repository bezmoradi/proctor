package main

func measureOriginalMain() {
	if measureRunning.began.IsZero() {
		measureFatal("not started")
		measureFatalf("%s\n", "not started")
		measureFatalln("not started")
	}
	measureExit(0)
}
