-- Roll back binaries before this migration. Retain live organization identity.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM organizations) THEN
        RAISE EXCEPTION 'organization profiles exist; keep this additive table when rolling back binaries';
    END IF;
END $$;
DROP TABLE organizations;
