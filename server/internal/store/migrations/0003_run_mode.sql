-- The mode of a run: started from the app's start command, or from its installed desktop build.
-- ADD COLUMN works on a STRICT table when the column is NOT NULL with a non-null default.
ALTER TABLE runs ADD COLUMN mode TEXT NOT NULL DEFAULT 'source' CHECK (mode IN ('source', 'desktop'));
