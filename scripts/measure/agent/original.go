package main

func originalMain() {
	if measured.began.IsZero() {
		measureFatal("not started")
		measureFatalf("%s\n", "not started")
		measureFatalln("not started")
	}
	measureExit(0)
}
