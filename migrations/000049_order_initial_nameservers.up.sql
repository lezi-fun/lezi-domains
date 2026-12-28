-- Initial DNS is a validated, buyer-confirmed snapshot, not a plugin grant.
ALTER TABLE orders ADD COLUMN initial_nameservers text NOT NULL DEFAULT '';
