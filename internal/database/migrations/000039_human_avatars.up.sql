-- Uploaded profile pictures. One per person; replaced on each upload.
-- The id is random and is the only way to fetch the image, so a picture
-- can't be found by guessing a person's id. The image is always our own
-- re-encoded JPEG, never the uploaded bytes.
CREATE TABLE human_avatars (
    id         TEXT PRIMARY KEY,
    human_id   TEXT NOT NULL UNIQUE REFERENCES humans(id) ON DELETE CASCADE,
    image      BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
