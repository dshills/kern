-- Test schema fixture for std/sqlite.
PRAGMA foreign_keys = ON;

CREATE TABLE accounts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    balance INTEGER NOT NULL CHECK (balance >= 0)
);

CREATE TABLE records (
    id INTEGER PRIMARY KEY,
    tag TEXT NOT NULL UNIQUE,
    i_val INTEGER,
    f_val REAL,
    t_val TEXT,
    b_val BLOB
);

CREATE TABLE ledger (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id INTEGER NOT NULL REFERENCES accounts(id),
    delta INTEGER NOT NULL,
    note TEXT
);
