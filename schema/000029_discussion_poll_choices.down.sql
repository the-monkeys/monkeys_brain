-- Refuse a lossy downgrade once multiple-choice polls have been used.
DO $$
BEGIN
    IF EXISTS (SELECT FROM discussion_posts WHERE poll_multiple)
       OR EXISTS (SELECT FROM discussion_poll_extra_choices) THEN
        RAISE EXCEPTION 'Cannot downgrade while multiple-choice polls exist';
    END IF;
END $$;
DROP TABLE discussion_poll_extra_choices;
ALTER TABLE discussion_posts DROP COLUMN poll_multiple;
