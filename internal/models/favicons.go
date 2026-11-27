package models

import "strings"

// ---- custom favicons per domain ----

func (s *Store) FaviconURL(domain string) (string, error) {
	var url string
	err := s.q.QueryRow(`SELECT url FROM domain_favicons WHERE domain = ?`, strings.ToLower(domain)).Scan(&url)
	if err != nil {
		return "", notFound(err)
	}
	return url, nil
}

func (s *Store) AllFaviconURLs() (map[string]string, error) {
	rows, err := s.q.Query(`SELECT domain, url FROM domain_favicons`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var d, u string
		if err := rows.Scan(&d, &u); err != nil {
			return nil, err
		}
		out[d] = u
	}
	return out, rows.Err()
}

func (s *Store) FaviconURLs(domains []string) (map[string]string, error) {
	out := map[string]string{}
	for _, d := range domains {
		u, err := s.FaviconURL(d)
		if err == ErrNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[strings.ToLower(d)] = u
	}
	return out, nil
}

// SetFaviconURL stores a custom favicon URL for a domain; an empty url removes it.
func (s *Store) SetFaviconURL(domain, url string) error {
	domain = strings.ToLower(domain)
	if url == "" {
		_, err := s.q.Exec(`DELETE FROM domain_favicons WHERE domain = ?`, domain)
		return err
	}
	_, err := s.q.Exec(`INSERT INTO domain_favicons (domain, url) VALUES (?, ?)
		ON CONFLICT(domain) DO UPDATE SET url = excluded.url`, domain, url)
	return err
}

func (s *Store) DeleteFaviconURLs(domains []string) error {
	for _, d := range domains {
		if err := s.SetFaviconURL(d, ""); err != nil {
			return err
		}
	}
	return nil
}
