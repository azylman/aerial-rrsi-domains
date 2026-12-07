package worker

// Process returns true when job ID is non-empty.
func Process(id string) bool {
	return id != ""
}
