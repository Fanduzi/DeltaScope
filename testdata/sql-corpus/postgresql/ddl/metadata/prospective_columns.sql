CREATE TABLE users (id BIGINT, "Email" TEXT);
ALTER TABLE users ADD COLUMN id BIGINT;
ALTER TABLE users RENAME COLUMN "Email" TO mail;
CREATE INDEX users_mail_idx ON users (mail);
CREATE INDEX users_missing_idx ON users (missing);
ALTER TABLE users ADD CONSTRAINT users_pkey PRIMARY KEY (id);
