CREATE DATABASE shop;
CREATE TABLE shop.users (
  id VARCHAR(64) PRIMARY KEY,
  email VARCHAR(255) NOT NULL,
  active BOOLEAN NOT NULL,
  balance DECIMAL(10,2) NOT NULL,
  created DATETIME(3) NOT NULL
);
CREATE TABLE shop.secrets (id VARCHAR(64) PRIMARY KEY, value VARCHAR(255) NOT NULL);
CREATE USER 'writer'@'%' IDENTIFIED BY 'drivers-writer';
GRANT SELECT, INSERT, UPDATE, DELETE ON shop.* TO 'writer'@'%';
CREATE USER 'reader'@'%' IDENTIFIED BY 'drivers-reader';
GRANT SELECT ON shop.users TO 'reader'@'%';
