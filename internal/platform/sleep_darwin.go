package platform

func SleepGuard() func(bool) error { return newAssertionSleepGuard() }
