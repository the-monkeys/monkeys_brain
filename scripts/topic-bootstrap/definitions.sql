BEGIN;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='30s';
LOCK TABLE topic_senses IN SHARE ROW EXCLUSIVE MODE;
CREATE TEMP TABLE monkeys_topic_seed(label TEXT,slug TEXT,display_label TEXT,category TEXT,definition TEXT) ON COMMIT DROP;
INSERT INTO monkeys_topic_seed(label,slug,display_label,category,definition) VALUES
('agriculture','agriculture','Agriculture','Science','The cultivation of crops, raising of livestock, farming methods, agricultural resources and food production.'),
('ai','artificial-intelligence','Artificial intelligence','Technology','Computer systems that perform tasks associated with human intelligence, including machine learning, reasoning, language processing, generative models and their practical applications.'),
('articles','written-articles','Written articles','Writing','Standalone written pieces that explain, analyse, report on or discuss a subject for readers in a publication or online.'),
('backend development','backend-development','Backend development','Technology','Building and operating the server side of applications, including APIs, databases, authentication, business logic, background jobs and service architecture.'),
('blogging','blogging','Blogging','Writing','Writing, publishing and maintaining blog posts, including personal or professional commentary, online publishing practice and the development of a blog readership.'),
('critical thinking','critical-thinking','Critical thinking','Learning & Development','Carefully analysing claims, evidence and assumptions, evaluating arguments, recognising bias and using reasoned judgment to solve problems or make decisions.'),
('cybersecurity','cybersecurity','Cybersecurity','Security','Protecting computer systems, networks, applications and data from unauthorised access, vulnerabilities, malicious attacks and other digital security threats.'),
('humans','human-life-and-society','Human life and society','General','People and human life, including human needs, behaviour, relationships, wellbeing and the ways people live and interact in society.'),
('infrastructure','physical-infrastructure','Physical infrastructure','Business','The physical facilities and public works that support communities and economic activity, including roads, transport, buildings, water, power and other essential services.'),
('infrastructure','computing-infrastructure','Computing infrastructure','Technology','The technical systems that run software and digital services, including servers, cloud resources, networks, storage, deployment platforms and operational reliability.'),
('journaling','reflective-journaling','Reflective journaling','Mindfulness','Keeping a personal written record of experiences, thoughts and feelings for reflection, self-awareness, mindfulness or personal development.'),
('market analysis','market-analysis','Market analysis','Business','Studying a market through demand, customers, competitors, prices, trends and other evidence to understand opportunities and support business decisions.'),
('netflix','netflix-platform','Netflix platform','Television','Netflix as a streaming platform and company, including its films and television programmes, subscription service, recommendations, streaming technology and product engineering.'),
('project-based learning','project-based-learning','Project-based learning','Learning & Development','Learning knowledge and skills by investigating a question or problem and carrying out a practical project that produces a meaningful result or artefact.'),
('public health','public-health','Public health','Health & Wellness','Protecting and improving the health of populations through disease prevention, health promotion, surveillance, public policy and organised community action.'),
('software engineering','software-engineering','Software engineering','Programming','The systematic design, development, testing, maintenance and operation of software, including engineering practices, architecture, reliability and collaboration.'),
('traffic','road-traffic','Road traffic','General','The movement of vehicles and road users through streets and transport networks, including congestion, road capacity, traffic management and travel conditions.'),
('traffic','web-traffic','Web traffic','Technology','Visits and requests received by websites, applications or online services, including readership, web analytics, search traffic, request volume and network load.'),
('writing','writing','Writing','Hobbies','Creating and revising written language to communicate ideas, tell stories, explain subjects or express thoughts, including composition, style and the writing process.');
WITH candidates AS (
 SELECT DISTINCT s.label,t.id,t.description,
   CASE WHEN t.description=s.label THEN 0 ELSE 1 END AS priority
 FROM monkeys_topic_seed s JOIN topics t
   ON lower(btrim(t.description))=lower(btrim(s.label))
), ranked AS (
 SELECT *,min(priority) OVER (PARTITION BY label) AS best FROM candidates
), resolved AS (
 SELECT label,min(id) AS topic_id FROM ranked
 WHERE priority=best GROUP BY label HAVING count(*)=1
)
INSERT INTO topic_senses
 (id,topic_id,sense_slug,display_label,category,definition,taxonomy_version,active)
SELECT gen_random_uuid(),r.topic_id,s.slug,s.display_label,s.category,
 s.definition,'monkeys-core-v1',TRUE
FROM monkeys_topic_seed s JOIN resolved r ON r.label=s.label
WHERE NOT EXISTS (SELECT 1 FROM topic_senses existing
 WHERE existing.topic_id=r.topic_id)
ON CONFLICT(topic_id,sense_slug) DO NOTHING;
SELECT count(*) AS active_bootstrap_definitions
 FROM topic_senses WHERE active AND taxonomy_version='monkeys-core-v1';
COMMIT;
