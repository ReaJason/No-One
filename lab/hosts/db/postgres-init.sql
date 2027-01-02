DROP VIEW IF EXISTS v_user_orders;
DROP TABLE IF EXISTS orders;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS paging_items;

CREATE TABLE users (
    id INTEGER PRIMARY KEY,
    email VARCHAR(160) NOT NULL,
    name VARCHAR(120) NOT NULL,
    label VARCHAR(64),
    big_id BIGINT NOT NULL,
    amount NUMERIC(38, 10) NOT NULL,
    payload BYTEA,
    note TEXT,
    CONSTRAINT uq_users_email UNIQUE (email)
);

CREATE INDEX idx_users_name ON users (name);

CREATE TABLE orders (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL,
    order_no VARCHAR(64) NOT NULL,
    total NUMERIC(18, 4) NOT NULL,
    CONSTRAINT uq_orders_no UNIQUE (order_no),
    CONSTRAINT fk_orders_user FOREIGN KEY (user_id) REFERENCES users (id)
);

CREATE VIEW v_user_orders AS
SELECT u.id AS user_id, u.email, u.name, o.order_no, o.total
FROM users u
JOIN orders o ON o.user_id = u.id;

INSERT INTO users (id, email, name, label, big_id, amount, payload, note) VALUES
(1, 'alice@lab.local', 'Alice', NULL, 9007199254740993, 1234567890123456789012345678.1234567890, E'\\x000102feff', '中文🚀 café 日本語'),
(2, 'bob@lab.local', 'Bob', 'NULL', 9007199254740993, -9876543210987654321098765432.0987654321, decode(repeat('deadbeef', 5000), 'hex'), 'literal NULL check'),
(3, 'carol@lab.local', 'Carol', 'active', 42, 100.5000000000, E'\\x4e6f4f6e65', 'third row');

INSERT INTO orders (id, user_id, order_no, total) VALUES
(101, 1, 'ORD-001', 199.9500),
(102, 2, 'ORD-002', 420.0000);

CREATE TABLE paging_items (
    id INTEGER PRIMARY KEY,
    code VARCHAR(32) NOT NULL,
    description TEXT
);

INSERT INTO paging_items (id, code, description)
SELECT g, 'ITEM-' || lpad(g::text, 4, '0'), 'row ' || g || ' 中文'
FROM generate_series(1, 300) AS g;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'noone_ro') THEN
        CREATE ROLE noone_ro LOGIN PASSWORD 'noone_ro_pass';
    END IF;
END $$;

GRANT CONNECT ON DATABASE noonelab TO noone_ro;
GRANT USAGE ON SCHEMA public TO noone_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO noone_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO noone_ro;
