package grpcclient

// Retry executes fn up to 5 attempts.
func Retry(fn func() error) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = fn(); err == nil {
			return nil
		}
	}
	return err
}
