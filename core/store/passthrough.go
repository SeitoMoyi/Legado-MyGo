package store

// SetPassthrough saves one raw backup file outside a restore transaction.
func (s *Store) SetPassthrough(name string, data []byte) error {
	_, err := s.db.Exec(`INSERT INTO backup_passthrough (name, data, time) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET data = excluded.data, time = excluded.time`, name, data, now())
	return err
}

// DeletePassthrough removes one raw backup file if present.
func (s *Store) DeletePassthrough(name string) error {
	_, err := s.db.Exec("DELETE FROM backup_passthrough WHERE name = ?", name)
	return err
}
