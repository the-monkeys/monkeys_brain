-- One day per calendar date. Reading again, editing or replying many times
-- on the same item that day cannot multiply credit. Only current public work
-- qualifies. Naive creation timestamps in the application are stored in UTC.
WITH members AS (
  SELECT u.id, u.account_id, u.username, trim(concat_ws(' ',u.first_name,u.last_name)) AS name,
    EXISTS (SELECT 1 FROM user_auth_info a JOIN email_validation_status v ON v.id=a.email_validation_status
            WHERE a.user_id=u.id AND v.status='Verified') AS verified
  FROM user_account u
  JOIN user_status s ON s.id=u.user_status AND s.status='Active'
  JOIN user_role r ON r.id=u.role_id AND r.role_desc='Viewer'
  WHERE NOT EXISTS (SELECT 1 FROM user_admin_flags f WHERE f.user_id=u.id AND f.flag_type IN ('bot','fake','spam'))
), public_groups AS (
  SELECT id, organizer_id, created_at FROM groups g WHERE visibility='public' AND status='published'
    AND NOT EXISTS (SELECT 1 FROM group_admin_flags f WHERE f.group_id=g.id)
), articles AS NOT MATERIALIZED (
  SELECT b.id,b.user_id,b.blog_id,b.created_at FROM blog b
  WHERE b.status='Published' AND b.audience='public'
    AND (b.group_id IS NULL OR b.group_id IN (SELECT id FROM public_groups))
    AND NOT EXISTS (SELECT 1 FROM blog_admin_flags f WHERE f.blog_id=b.id)
), threads AS NOT MATERIALIZED (
  SELECT p.id,p.public_id,p.author_id,p.created_at FROM discussion_posts p
  WHERE p.status='visible' AND p.audience='public'
    AND (p.group_id IS NULL OR p.group_id IN (SELECT id FROM public_groups))
), meetings AS NOT MATERIALIZED (
  SELECT e.id,e.organizer_id,e.created_at FROM events e
  WHERE e.status IN ('published','live','completed') AND e.visibility='public'
    AND (e.group_id IS NULL OR e.group_id IN (SELECT id FROM public_groups))
    AND NOT EXISTS (SELECT 1 FROM event_admin_flags f WHERE f.event_id=e.id)
), reads AS (
  SELECT m.id, r.day, r.kind, r.item
  FROM jsonb_to_recordset($3::jsonb) AS r(account_id text, day date, kind text, item text)
  JOIN user_account m ON m.account_id=r.account_id
), work(user_id, at_time, kind, item) AS (
  SELECT user_id, created_at AT TIME ZONE 'UTC', 'post', 'a'||id FROM articles
  UNION ALL
  SELECT author_id, created_at, 'post', 'd'||id FROM threads
  UNION ALL
  SELECT c.user_id,c.created_at AT TIME ZONE 'UTC','reply','a'||b.id
  FROM blog_comments c JOIN articles b ON b.id=c.blog_id WHERE c.user_id<>b.user_id
    AND NOT EXISTS (SELECT 1 FROM co_author_permissions p WHERE p.blog_id=b.id AND p.co_author_id=c.user_id)
  UNION ALL
  SELECT r.author_id,r.created_at,'reply','d'||p.id
  FROM discussion_replies r JOIN threads p ON p.id=r.post_id
  WHERE r.status='visible' AND r.author_id<>p.author_id
  UNION ALL
  SELECT organizer_id,created_at AT TIME ZONE 'UTC','community','g'||id FROM public_groups
  UNION ALL
  SELECT organizer_id,created_at AT TIME ZONE 'UTC','community','e'||id FROM meetings
  UNION ALL
  SELECT a.user_id,a.checked_in_at AT TIME ZONE 'UTC','community','e'||e.id
  FROM event_attendees a JOIN meetings e ON e.id=a.event_id
  WHERE a.status='confirmed' AND a.attendance_status='checked_in' AND a.user_id<>e.organizer_id
), actions AS (
  SELECT r.id, r.day, 'article' AS kind, r.item FROM reads r
  JOIN articles b ON r.kind='read_duration' AND b.blog_id=r.item
  WHERE b.user_id<>r.id AND NOT EXISTS (
    SELECT 1 FROM co_author_permissions p WHERE p.blog_id=b.id AND p.co_author_id=r.id)
  UNION
  SELECT r.id,r.day,'discussion',r.item FROM reads r
  JOIN threads p ON r.kind='discussion_duration' AND p.public_id=r.item WHERE p.author_id<>r.id
  UNION
  SELECT user_id,(at_time AT TIME ZONE 'Asia/Kolkata')::date,kind,item FROM work
  WHERE at_time >= $1::timestamptz AND at_time < $2::timestamptz
), daily AS (
  SELECT id,day,LEAST(5,count(*)) AS points,
    count(*) FILTER (WHERE kind='article') AS articles,
    count(*) FILTER (WHERE kind='discussion') AS discussions,
    count(*) FILTER (WHERE kind='post') AS posts,
    count(*) FILTER (WHERE kind='reply') AS replies,
    count(*) FILTER (WHERE kind='community') AS community
  FROM actions GROUP BY id,day
), totals AS (
  SELECT id,count(*) AS days,sum(points) AS points,sum(articles) AS articles,
         sum(discussions) AS discussions,sum(posts) AS posts,sum(replies) AS replies,sum(community) AS community
  FROM daily GROUP BY id
)
SELECT count(*) OVER (),rank() OVER standings,count(*) OVER (PARTITION BY days,points),
       username,name,verified,days,points,articles,discussions,posts,replies,community
FROM totals JOIN members USING (id)
WINDOW standings AS (ORDER BY days DESC,points DESC)
ORDER BY days DESC,points DESC,username,id LIMIT $4;
