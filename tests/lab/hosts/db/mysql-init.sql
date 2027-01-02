SET NAMES utf8mb4;

CREATE DATABASE IF NOT EXISTS noonelab CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
USE noonelab;

DROP VIEW IF EXISTS v_user_orders;
DROP TABLE IF EXISTS orders;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS paging_items;
DROP TABLE IF EXISTS gbk_notes;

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

INSERT INTO paging_items (id, code, description)
WITH RECURSIVE seq AS (
    SELECT 1 AS n
    UNION ALL
    SELECT n + 1 FROM seq WHERE n < 300
)
SELECT n, CONCAT('ITEM-', LPAD(n, 4, '0')), CONCAT('row ', n, ' 中文') FROM seq;

CREATE TABLE gbk_notes (
    id INT PRIMARY KEY,
    title VARCHAR(64) NOT NULL,
    content VARCHAR(255) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=gbk COLLATE=gbk_chinese_ci;

INSERT INTO gbk_notes (id, title, content) VALUES
(1, 'GBK测试', '中文字符集兼容验证'),
(2, '报表记录', '多字节编码读写验证');

CREATE USER IF NOT EXISTS 'noone_ro'@'%' IDENTIFIED BY 'noone_ro_pass';
GRANT SELECT ON noonelab.* TO 'noone_ro'@'%';
FLUSH PRIVILEGES;
