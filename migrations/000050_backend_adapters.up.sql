ALTER TABLE orders ADD COLUMN registrar_snapshot TEXT NOT NULL DEFAULT '';
CREATE TABLE registrar_dispatches (
 provider VARCHAR(20) NOT NULL,
 domain TEXT NOT NULL,
 intent_digest CHAR(64) NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY(provider,domain)
);
