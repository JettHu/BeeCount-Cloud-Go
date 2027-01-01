-- One atomically replaceable public document per base. No user or book IDs.
CREATE TABLE fx_latest (
 base TEXT PRIMARY KEY CHECK(length(base) BETWEEN 3 AND 8 AND base NOT GLOB '*[^A-Z]*'),
 provider TEXT NOT NULL, as_of TEXT NOT NULL, received INTEGER NOT NULL,
 quotes TEXT NOT NULL CHECK(json_valid(quotes) AND json_type(quotes)='object')
) WITHOUT ROWID;
