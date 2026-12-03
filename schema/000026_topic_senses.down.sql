-- Roll back only the new registry. Legacy topics and follows are retained.
DROP TABLE IF EXISTS topic_senses;
