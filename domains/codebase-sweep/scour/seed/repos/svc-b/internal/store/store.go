package store

// Store persists key-value entries.
type Store struct {
	data            map[string]string
	testHookOnWrite func()
}

// Write stores a key-value pair.
func (s *Store) Write(k, v string) {
	if s.data == nil {
		s.data = make(map[string]string)
	}
	s.data[k] = v
	if s.testHookOnWrite != nil {
		s.testHookOnWrite()
	}
}
