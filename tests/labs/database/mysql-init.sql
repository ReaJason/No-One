SET NAMES utf8mb4;

CREATE TABLE users (
    id INT PRIMARY KEY,
    email VARCHAR(160) NOT NULL,
    name VARCHAR(120) NOT NULL,
    label VARCHAR(64) NULL,
    big_id BIGINT NOT NULL,
    amount DECIMAL(38, 10) NOT NULL,
    payload LONGBLOB NULL,
    note TEXT NULL,
    UNIQUE KEY uq_users_email (email),
    KEY idx_users_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE orders (
    id INT PRIMARY KEY,
    user_id INT NOT NULL,
    order_no VARCHAR(64) NOT NULL,
    total DECIMAL(18, 4) NOT NULL,
    UNIQUE KEY uq_orders_no (order_no),
    CONSTRAINT fk_orders_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE VIEW v_user_orders AS
SELECT u.id AS user_id, u.email, u.name, o.order_no, o.total
FROM users u
JOIN orders o ON o.user_id = u.id;

INSERT INTO users (id, email, name, label, big_id, amount, payload, note) VALUES
(1, 'alice@lab.local', 'Alice', NULL, 9007199254740993, 1234567890123456789012345678.1234567890, UNHEX('000102FEFF'), '中文🚀 café 日本語'),
(2, 'bob@lab.local', 'Bob', 'NULL', 9007199254740993, -9876543210987654321098765432.0987654321, UNHEX(REPEAT('DEADBEEF', 5000)), 'literal NULL check'),
(3, 'carol@lab.local', 'Carol', 'active', 42, 100.5000000000, UNHEX('4E6F4F6E65'), 'third row');

INSERT INTO orders (id, user_id, order_no, total) VALUES
(101, 1, 'ORD-001', 199.9500),
(102, 2, 'ORD-002', 420.0000);

CREATE TABLE paging_items (
    id INT PRIMARY KEY,
    code VARCHAR(32) NOT NULL,
    description TEXT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO paging_items (id, code, description) VALUES
(1, 'ITEM-001', 'row 1 中文'),
(2, 'ITEM-002', 'row 2 中文'),
(3, 'ITEM-003', 'row 3 中文'),
(4, 'ITEM-004', 'row 4 中文'),
(5, 'ITEM-005', 'row 5 中文'),
(6, 'ITEM-006', 'row 6 中文'),
(7, 'ITEM-007', 'row 7 中文'),
(8, 'ITEM-008', 'row 8 中文'),
(9, 'ITEM-009', 'row 9 中文'),
(10, 'ITEM-010', 'row 10 中文'),
(11, 'ITEM-011', 'row 11 中文'),
(12, 'ITEM-012', 'row 12 中文'),
(13, 'ITEM-013', 'row 13 中文'),
(14, 'ITEM-014', 'row 14 中文'),
(15, 'ITEM-015', 'row 15 中文'),
(16, 'ITEM-016', 'row 16 中文'),
(17, 'ITEM-017', 'row 17 中文'),
(18, 'ITEM-018', 'row 18 中文'),
(19, 'ITEM-019', 'row 19 中文'),
(20, 'ITEM-020', 'row 20 中文'),
(21, 'ITEM-021', 'row 21 中文'),
(22, 'ITEM-022', 'row 22 中文'),
(23, 'ITEM-023', 'row 23 中文'),
(24, 'ITEM-024', 'row 24 中文'),
(25, 'ITEM-025', 'row 25 中文');
