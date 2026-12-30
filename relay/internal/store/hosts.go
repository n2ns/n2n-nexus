package store

import "nexus/link"

// RememberHost binds the computer ID to its current registration, also after a rename.
func (s *Store) RememberHost(device int64, h link.Host) error {
	n, err := affected(s.db.Exec(`INSERT INTO hosts (id, name, device)
		SELECT ?, ?, id FROM devices WHERE id = ? AND kind = 'host' AND revoked_at IS NULL
		ON CONFLICT (id) DO UPDATE SET device = excluded.device, name = excluded.name`, h.ID, h.Name, device))
	if err == nil && n == 0 {
		return ErrNoDevice
	}
	return err
}

// Hosts returns all known computers, even while they are offline. Revocation removes them.
func (s *Store) Hosts() ([]link.Host, error) {
	rows, err := s.db.Query("SELECT id, name FROM hosts ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []link.Host
	for rows.Next() {
		var h link.Host
		if err := rows.Scan(&h.ID, &h.Name); err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}
