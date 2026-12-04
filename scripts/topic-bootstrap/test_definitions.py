"""SQL selection invariants; PostgreSQL startup remains an integration check."""
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import tempfile
import unittest
import uuid

HERE = Path(__file__).resolve().parent
SQL = (HERE / "definitions.sql").read_text()
SEED = SQL[SQL.index("INSERT INTO monkeys_topic_seed"):SQL.index("WITH candidates AS")]
APPLY = SQL[SQL.index("WITH candidates AS"):SQL.index("SELECT count(*) AS active_bootstrap_definitions")]

class DefinitionBootstrap(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.db.create_function("btrim", 1, lambda value: value.strip())
        self.db.create_function("gen_random_uuid", 0, lambda: str(uuid.uuid4()))
        self.db.executescript("""
            CREATE TABLE topics(id INTEGER PRIMARY KEY,description TEXT);
            CREATE TABLE topic_senses(id TEXT,topic_id INTEGER,sense_slug TEXT,
                display_label TEXT,category TEXT,definition TEXT,
                taxonomy_version TEXT,active BOOLEAN,definition_version INTEGER DEFAULT 1,
                UNIQUE(topic_id,sense_slug));
            CREATE TEMP TABLE monkeys_topic_seed(label TEXT,slug TEXT,
                display_label TEXT,category TEXT,definition TEXT);
        """ + SEED)

    def test_resolves_existing_labels_without_creating_topics(self):
        self.db.executemany("INSERT INTO topics VALUES(?,?)", [(1,"traffic"),(2,"Cybersecurity"),(3,"Unknown authored topic")])
        self.db.executescript(APPLY)
        self.assertEqual(self.db.execute("SELECT topic_id,sense_slug FROM topic_senses ORDER BY topic_id,sense_slug").fetchall(), [(1,"road-traffic"),(1,"web-traffic"),(2,"cybersecurity")])
        self.assertEqual(self.db.execute("SELECT * FROM topics ORDER BY id").fetchall(), [(1,"traffic"),(2,"Cybersecurity"),(3,"Unknown authored topic")])

    def test_rerun_changes_no_rows_or_versions(self):
        self.db.execute("INSERT INTO topics VALUES(1,'traffic')")
        self.db.executescript(APPLY)
        original = self.db.execute("SELECT * FROM topic_senses ORDER BY id").fetchall()
        self.db.executescript(APPLY)
        self.assertEqual(self.db.execute("SELECT * FROM topic_senses ORDER BY id").fetchall(), original)

    def test_preserves_operator_meanings_including_inactive_rows_and_other_taxonomies(self):
        for taxonomy in ("monkeys-core-v1", "operator-v4"):
            for active in (True, False):
                with self.subTest(taxonomy=taxonomy, active=active):
                    self.setUp()
                    self.db.execute("INSERT INTO topics VALUES(1,'traffic')")
                    self.db.execute("INSERT INTO topic_senses VALUES('operator',1,'custom','Reviewed','Transport','Keep this',?,?,7)", (taxonomy,active))
                    original = self.db.execute("SELECT * FROM topic_senses").fetchall()
                    self.db.executescript(APPLY)
                    self.assertEqual(self.db.execute("SELECT * FROM topic_senses").fetchall(), original)

    def test_exact_authored_label_wins_over_capitalised_legacy_duplicate(self):
        self.db.executemany("INSERT INTO topics VALUES(?,?)", [(1,"Writing"),(2,"writing"),(3,"WRITING")])
        self.db.executescript(APPLY)
        self.assertEqual(self.db.execute("SELECT topic_id FROM topic_senses").fetchall(), [(2,)])

    def test_ambiguous_exact_labels_abstain(self):
        self.db.executemany("INSERT INTO topics VALUES(?,?)", [(1,"traffic"),(2,"traffic")])
        self.db.executescript(APPLY)
        self.assertEqual(self.db.execute("SELECT count(*) FROM topic_senses").fetchone()[0],0)

    def test_empty_topic_table_is_unchanged(self):
        self.db.executescript(APPLY)
        self.assertEqual(self.db.execute("SELECT count(*) FROM topics").fetchone()[0],0)
        self.assertEqual(self.db.execute("SELECT count(*) FROM topic_senses").fetchone()[0],0)

    def test_disabled_shell_does_not_contact_postgres(self):
        shell = shutil.which("sh")
        if not shell and os.name == "nt":
            candidate = Path(os.environ.get("ProgramFiles", "C:/Program Files"))/"Git/bin/sh.exe"
            shell = str(candidate) if candidate.exists() else None
        if not shell:
            self.skipTest("POSIX shell unavailable")
        env = os.environ.copy()
        env.update(TOPIC_SEMANTICS_ENABLED="false", PATH="", PGHOST="not-a-server")
        result = subprocess.run([shell,str(HERE/"definitions.sh")],env=env,capture_output=True,text=True,timeout=5)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertIn("disabled",result.stdout)

if __name__ == "__main__":
    unittest.main()
