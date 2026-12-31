BEGIN TRANSACTION;
CREATE TABLE application_assessments (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id),
 fit_level TEXT NOT NULL DEFAULT '' CHECK(fit_level IN ('','High','Medium','Low')),
 fit_evidence TEXT NOT NULL DEFAULT '',
 transferable_skills TEXT NOT NULL DEFAULT '',
 gaps TEXT NOT NULL DEFAULT '',
 uncertainty TEXT NOT NULL DEFAULT '',
 predicted_interest TEXT NOT NULL DEFAULT '' CHECK(predicted_interest IN ('','High','Medium','Low')),
 interest_reasoning TEXT NOT NULL DEFAULT '',
 owner_interest TEXT NOT NULL DEFAULT '' CHECK(owner_interest IN ('','High','Medium','Low')),
 CHECK(fit_level = '' OR trim(fit_evidence) <> '')
) STRICT;
CREATE TABLE application_contacts (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 position INTEGER NOT NULL CHECK(position>=0), name TEXT NOT NULL, role TEXT NOT NULL,
 email TEXT NOT NULL, url TEXT NOT NULL, PRIMARY KEY(application_id,position)
) STRICT;
CREATE TABLE application_event_revisions (
 event_id INTEGER NOT NULL REFERENCES application_events(id),
 revision INTEGER NOT NULL CHECK(revision > 0),
 kind TEXT NOT NULL CHECK(kind IN ('interview', 'assessment', 'other')),
 title TEXT NOT NULL CHECK(trim(title) <> ''),
 at TEXT NOT NULL, place TEXT NOT NULL, contacts TEXT NOT NULL, notes TEXT NOT NULL,
 deadline TEXT NOT NULL, outcome TEXT NOT NULL, next_step TEXT NOT NULL,
 PRIMARY KEY(event_id, revision)
) STRICT;
CREATE TABLE application_events (
 id INTEGER PRIMARY KEY,
 application_id INTEGER NOT NULL REFERENCES applications(id)
) STRICT;
CREATE TABLE application_sent_files (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 path TEXT PRIMARY KEY, digest BLOB NOT NULL CHECK(length(digest)=32)
) STRICT;
CREATE TABLE applications (
 id INTEGER PRIMARY KEY, folder TEXT NOT NULL UNIQUE,
 track_id INTEGER NOT NULL REFERENCES tracks(id),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>=1),
 title TEXT NOT NULL CHECK(trim(title)<>''), company TEXT NOT NULL CHECK(trim(company)<>''),
 url TEXT, aggregator_url TEXT, closes TEXT, fit TEXT, posted TEXT, posted_label TEXT,
 applicants INTEGER CHECK(applicants>=0), source TEXT, filter_reason TEXT, filter_note TEXT,
 filter_overruled INTEGER CHECK(filter_overruled IN (0,1)), followed_up TEXT, close_reason TEXT,
 resume_only INTEGER CHECK(resume_only IN (0,1)),
 cover_letter_requirement TEXT CHECK(cover_letter_requirement IN ('required','requested','omitted','unclear')), location TEXT, work_arrangement TEXT,
 recruiter TEXT, employment_type TEXT, term_months INTEGER CHECK(term_months>0),
 extension TEXT, sponsorship TEXT, pay_min REAL, pay_max REAL, pay_unit TEXT, currency TEXT,
 closes_unclear INTEGER CHECK(closes_unclear IN (0,1)), jd_completeness TEXT, added_by TEXT,
 search_query TEXT, listing TEXT, listing_checked TEXT, salary_expected REAL,
 salary_basis TEXT, salary_stated_as TEXT, next_at TEXT, next_what TEXT
) STRICT;
INSERT INTO "applications" VALUES(1,'jobs/SWE/fern',1,1,'Engineer','Fern Systems','https://example.org/fern',NULL,NULL,NULL,'2026-09-04','20d ago',0,'greenhouse',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
CREATE TABLE browser_submissions (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id),
 attempt TEXT NOT NULL UNIQUE,
 revision INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('prepared','verify')),
 resume BLOB NOT NULL CHECK(length(resume)=32),
 letter BLOB CHECK(length(letter)=32),
 manifest BLOB CHECK(length(manifest)=32)
) STRICT;
INSERT INTO "browser_submissions" VALUES(1,'56IOII25AJPMVYNWPJYXUNKFXB',1,'prepared',X'6A9ADAD7CCA47EBEAC1C6176B0EB77318939F78239BA761DDC238AE872546E47',X'0D5EAF93466A7CE2194DABA734CF2077D6BF5CCBAE0FA7DC182BBE8968A3C6B8',NULL);
CREATE TABLE deleted_items (
 id INTEGER PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind<>''),
 name TEXT NOT NULL,
 snapshot BLOB NOT NULL,
 actor TEXT NOT NULL,
 deleted_at TEXT NOT NULL
) STRICT;
CREATE TABLE discovery_thresholds (
 track_id INTEGER REFERENCES tracks(id) ON DELETE CASCADE,
 minimum_fit TEXT CHECK(minimum_fit IN ('High','Medium','Low')),
 minimum_interest TEXT NOT NULL CHECK(minimum_interest IN ('','High','Medium','Low')),
 revision INTEGER NOT NULL CHECK(revision>0)
) STRICT;
CREATE TABLE document_versions (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 application_id INTEGER NOT NULL REFERENCES applications(id),
 name TEXT NOT NULL, digest BLOB NOT NULL CHECK(length(digest)=32),
 actor TEXT NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL,
 attachment_name TEXT, source BLOB, pending INTEGER NOT NULL CHECK(pending IN (0,1))
) STRICT;
INSERT INTO "document_versions" VALUES(1,1,'out/Cover Letter.pdf',X'0D5EAF93466A7CE2194DABA734CF2077D6BF5CCBAE0FA7DC182BBE8968A3C6B8','Unknown','Imported','2026-12-31T10:02:56.774036948Z','',NULL,0);
INSERT INTO "document_versions" VALUES(2,1,'out/Resume.pdf',X'6A9ADAD7CCA47EBEAC1C6176B0EB77318939F78239BA761DDC238AE872546E47','Unknown','Imported','2026-12-31T10:02:56.774141328Z','',NULL,0);
CREATE TABLE interview_answers (topic TEXT PRIMARY KEY) STRICT;
CREATE TABLE interview_preparation (
 id INTEGER PRIMARY KEY,
 event_id INTEGER NOT NULL,
 event_revision INTEGER NOT NULL,
 saved_at TEXT NOT NULL,
 practice TEXT NOT NULL CHECK(json_valid(practice) AND json_type(practice) = 'array'),
 employer_questions TEXT NOT NULL CHECK(json_valid(employer_questions) AND json_type(employer_questions) = 'array'),
 FOREIGN KEY(event_id, event_revision) REFERENCES application_event_revisions(event_id, revision)
) STRICT;
CREATE TABLE onboarding (
 id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>=0),
 pending INTEGER REFERENCES resume_sources(id), draft TEXT NOT NULL
) STRICT;
INSERT INTO "onboarding" VALUES(1,0,NULL,'');
CREATE TABLE paused_tracks (
 track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "paused_tracks" VALUES(1);
CREATE TABLE preferences (
 name TEXT PRIMARY KEY,
 value TEXT NOT NULL CHECK(json_valid(value))
) STRICT;
INSERT INTO "preferences" VALUES('tracks','[]');
CREATE TABLE profile_records (
 id INTEGER PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('evidence','private','document')),
 document TEXT UNIQUE,
 CHECK((kind='document') = (document IS NOT NULL))
) STRICT;
CREATE TABLE profile_sections (
 document TEXT NOT NULL,
 position INTEGER NOT NULL CHECK(position>=0),
 heading TEXT NOT NULL,
 content TEXT NOT NULL,
 PRIMARY KEY(document,position)
) STRICT;
CREATE TABLE profile_versions (
 id INTEGER PRIMARY KEY,
 record INTEGER NOT NULL REFERENCES profile_records(id),
 content TEXT,
 source TEXT NOT NULL CHECK(trim(source)<>''),
 actor TEXT NOT NULL CHECK(actor IN ('Owner','Harness','Import')),
 application TEXT NOT NULL,
 reason TEXT NOT NULL,
 created TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE TABLE resume_sources (
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, path TEXT NOT NULL UNIQUE
) STRICT;
CREATE TABLE role_aliases (
 role_id INTEGER NOT NULL REFERENCES target_roles(id),
 position INTEGER NOT NULL CHECK(position>=0),
 title TEXT NOT NULL CHECK(trim(title)<>''),
 PRIMARY KEY(role_id,position)
) STRICT;
CREATE TABLE role_catalogue (
 id INTEGER PRIMARY KEY CHECK(id=1),
 metadata TEXT NOT NULL CHECK(json_valid(metadata))
) STRICT;
CREATE TABLE search_preferences (
 track_id INTEGER REFERENCES tracks(id) ON DELETE CASCADE,
 category TEXT NOT NULL CHECK(category IN ('salary','location','arrangement','sources','search')),
 value TEXT CHECK(value IS NULL OR json_valid(value)),
 revision INTEGER NOT NULL CHECK(revision > 0)
) STRICT;
CREATE TABLE setting_items (
 preference TEXT NOT NULL REFERENCES preferences(name) ON DELETE CASCADE,
 position INTEGER NOT NULL CHECK(position>=0),
 name TEXT,
 value TEXT NOT NULL CHECK(json_valid(value)),
 PRIMARY KEY(preference,position), UNIQUE(preference,name)
) STRICT;
CREATE TABLE skipped_ads (
 track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
 ad_key TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(length(reason)>0),
 PRIMARY KEY(track_id,ad_key)
) STRICT;
CREATE TABLE status_history (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 seq INTEGER NOT NULL CHECK(seq>=1),
 status TEXT NOT NULL CHECK(status IN ('Lead','Shortlisted','Draft','Applied','Interviewing','Offer','Accepted','Rejected','Withdrawn','Dismissed')),
 at TEXT NOT NULL CHECK(length(at)>=10),
 approx INTEGER NOT NULL CHECK(approx IN (0,1)),
 PRIMARY KEY(application_id,seq)
) STRICT;
INSERT INTO "status_history" VALUES(1,1,'Lead','2026-09-24',1);
CREATE TABLE target_roles (
 id INTEGER PRIMARY KEY,
 track_id INTEGER NOT NULL REFERENCES tracks(id),
 position INTEGER NOT NULL UNIQUE CHECK(position>=0),
 attributes TEXT NOT NULL CHECK(json_valid(attributes)),
 legacy_id TEXT GENERATED ALWAYS AS (json_extract(attributes,'$.id')) STORED UNIQUE NOT NULL
) STRICT;
CREATE TABLE track_positioning (
 track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
 emphasis TEXT NOT NULL,
 tone TEXT NOT NULL,
 restrictions TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision > 0)
) STRICT;
CREATE TABLE tracks (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE CHECK(trim(name) <> ''), position INTEGER NOT NULL UNIQUE CHECK(position >= 0), revision INTEGER NOT NULL DEFAULT 1 CHECK(revision >= 1)) STRICT;
INSERT INTO "tracks" VALUES(1,'SWE',0,1);
CREATE UNIQUE INDEX discovery_scope ON discovery_thresholds(coalesce(track_id,0));
CREATE UNIQUE INDEX search_preferences_scope
ON search_preferences(coalesce(track_id,0),category);
CREATE INDEX profile_versions_by_record ON profile_versions(record,id);
CREATE TRIGGER immutable_update BEFORE UPDATE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
CREATE TRIGGER immutable_delete BEFORE DELETE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
CREATE INDEX application_events_by_application ON application_events(application_id);
CREATE INDEX interview_preparation_by_event ON interview_preparation(event_id, id);
CREATE INDEX document_history ON document_versions(application_id,name,id);
DELETE FROM "sqlite_sequence";
INSERT INTO "sqlite_sequence" VALUES('document_versions',2);
COMMIT;
PRAGMA user_version=3;
