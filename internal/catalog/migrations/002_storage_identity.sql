CREATE TABLE library_identity (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    id uuid NOT NULL DEFAULT gen_random_uuid()
);

INSERT INTO library_identity(singleton) VALUES(true);