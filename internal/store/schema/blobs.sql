CREATE TABLE attachment_blobs(
  id TEXT PRIMARY KEY REFERENCES attachment_files(id) ON DELETE CASCADE,
  data BLOB NOT NULL
);
