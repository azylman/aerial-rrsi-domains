package storage

type BoltStore struct{}

func (b *BoltStore) Get(key string) (string, bool) {
	return "", false
}
