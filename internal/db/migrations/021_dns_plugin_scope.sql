-- DNS plugins used to apply to all hosts always; now apply_all decides.
UPDATE plugins SET apply_all = 1 WHERE key IN
    ('cloudflare', 'duckdns', 'digitalocean', 'hetzner', 'ovh', 'godaddy', 'googleclouddns', 'namecheap', 'route53', 'transip');
