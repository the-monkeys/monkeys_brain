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
  SELECT id, slug, organizer_id, created_at FROM groups g WHERE visibility='public' AND status='published'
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
  SELECT e.id,e.slug,e.organizer_id,e.created_at FROM events e
  WHERE e.status IN ('published','live','completed') AND e.visibility='public'
    AND (e.group_id IS NULL OR e.group_id IN (SELECT id FROM public_groups))
    AND NOT EXISTS (SELECT 1 FROM event_admin_flags f WHERE f.event_id=e.id)
), reads AS (
  SELECT m.id,r.day,r.kind,r.item,to_timestamp(r.first_ms / 1000.0) AS at_time,
    r.longest_ms,coalesce(r.occurrences,1) AS occurrences
  FROM jsonb_to_recordset($3::jsonb) AS r(account_id text, day date, kind text, item text,
    first_ms bigint, longest_ms int, occurrences int)
  JOIN user_account m ON m.account_id=r.account_id
), work(user_id, at_time, kind, item) AS (
  SELECT user_id, created_at AT TIME ZONE 'UTC', 'article_post', blog_id FROM articles
  UNION ALL
  SELECT author_id, created_at, 'discussion_post', public_id FROM threads
  UNION ALL
  SELECT c.user_id,c.created_at AT TIME ZONE 'UTC','article_reply',b.blog_id
  FROM blog_comments c JOIN articles b ON b.id=c.blog_id WHERE c.user_id<>b.user_id
    AND NOT EXISTS (SELECT 1 FROM co_author_permissions p WHERE p.blog_id=b.id AND p.co_author_id=c.user_id)
  UNION ALL
  SELECT r.author_id,r.created_at,'discussion_reply',p.public_id
  FROM discussion_replies r JOIN threads p ON p.id=r.post_id
  WHERE r.status='visible' AND r.author_id<>p.author_id
  UNION ALL
  SELECT organizer_id,created_at AT TIME ZONE 'UTC','group_created',slug FROM public_groups
  UNION ALL
  SELECT organizer_id,created_at AT TIME ZONE 'UTC','event_created',slug FROM meetings
  UNION ALL
  SELECT a.user_id,a.checked_in_at AT TIME ZONE 'UTC','event_checkin',e.slug
  FROM event_attendees a JOIN meetings e ON e.id=a.event_id
  WHERE a.status='confirmed' AND a.attendance_status='checked_in' AND a.user_id<>e.organizer_id
), eligible AS (
  SELECT r.id,r.day,'article_read' AS kind,r.item,r.at_time,r.longest_ms,r.occurrences FROM reads r
  JOIN articles b ON r.kind='read_duration' AND b.blog_id=r.item
  WHERE b.user_id<>r.id AND NOT EXISTS (
    SELECT 1 FROM co_author_permissions p WHERE p.blog_id=b.id AND p.co_author_id=r.id)
  UNION ALL
  SELECT r.id,r.day,'discussion_read',r.item,r.at_time,r.longest_ms,r.occurrences FROM reads r
  JOIN threads p ON r.kind='discussion_duration' AND p.public_id=r.item WHERE p.author_id<>r.id
  UNION ALL
  SELECT user_id,(at_time AT TIME ZONE 'Asia/Kolkata')::date,kind,item,at_time,NULL,1 FROM work
  WHERE at_time >= $1::timestamptz AND at_time < $2::timestamptz
), actions AS (
  SELECT id,day,kind,item,min(at_time) AS first_at,max(longest_ms) AS longest_ms,sum(occurrences) AS occurrences,
    (row_number() OVER (PARTITION BY id,day ORDER BY min(at_time),kind,item) <= 5)::int AS points
  FROM eligible GROUP BY id,day,kind,item
), totals AS (
  SELECT id,count(DISTINCT day) AS days,sum(points) AS points,
    count(*) FILTER (WHERE kind='article_read') AS articles,
    count(*) FILTER (WHERE kind='discussion_read') AS discussions,
    count(*) FILTER (WHERE kind IN ('article_post','discussion_post')) AS posts,
    count(*) FILTER (WHERE kind IN ('article_reply','discussion_reply')) AS replies,
    count(*) FILTER (WHERE kind IN ('group_created','event_created','event_checkin')) AS community
  FROM actions GROUP BY id
), ranked AS (
  SELECT count(*) OVER () AS total,rank() OVER standings AS place,count(*) OVER (PARTITION BY days,points) AS tied,
    username,name,verified,days,points,articles,discussions,posts,replies,community,account_id,id
  FROM totals JOIN members USING (id)
  WINDOW standings AS (ORDER BY days DESC,points DESC)
  ORDER BY days DESC,points DESC,username,id LIMIT $4
), credited AS (
  -- Bound comparison to the displayed members and five scored actions per day.
  SELECT r.account_id,a.day,a.kind,a.item,a.first_at FROM ranked r JOIN actions a USING (id)
  WHERE a.points=1 AND a.kind IN ('article_read','discussion_read','article_reply','discussion_reply')
), matches AS (
  SELECT a.account_id, b.account_id AS peer, count(DISTINCT (split_part(a.kind,'_',1),a.item)) AS items
  FROM credited a JOIN credited b USING (day,kind,item)
  WHERE a.account_id<>b.account_id AND b.first_at BETWEEN a.first_at - interval '90 seconds' AND a.first_at + interval '90 seconds'
  GROUP BY a.account_id,b.account_id
  HAVING count(DISTINCT (split_part(a.kind,'_',1),a.item)) >= 3
)
-- Only the selected ranked account can return details. Apply the cap before paging.
SELECT total,place,tied,username,name,verified,days,points,articles,discussions,posts,replies,community,account_id,
  CASE WHEN account_id=$5 AND $5<>'' THEN (
    SELECT jsonb_agg(jsonb_build_object(
      'day',a.day, 'clock',to_char(a.first_at AT TIME ZONE 'Asia/Kolkata','HH24:MI'),
      'kind',a.kind,'item',a.item,'points',a.points,'occurrences',a.occurrences,'longest_ms',a.longest_ms,
      'reply_ref',CASE WHEN a.kind='discussion_reply' THEN (
        SELECT r.public_id FROM discussion_replies r JOIN threads p ON p.id=r.post_id
        WHERE p.public_id=a.item AND r.author_id=a.id AND r.created_at=a.first_at AND r.status='visible'
        ORDER BY r.id LIMIT 1) END,
      'title',CASE split_part(a.kind,'_',1)
        WHEN 'discussion' THEN (SELECT left(body,180) FROM discussion_posts WHERE public_id=a.item)
        WHEN 'group' THEN (SELECT name FROM groups WHERE slug=a.item)
        WHEN 'event' THEN (SELECT title FROM events WHERE slug=a.item)
      END
    ) ORDER BY a.day DESC,a.first_at,a.kind,a.item)
    FROM (SELECT * FROM actions WHERE id=ranked.id
          ORDER BY day DESC,first_at,kind,item LIMIT $4 OFFSET $6) a
  ) END AS entries,
  (SELECT jsonb_object_agg(peer,items) FROM matches WHERE account_id=ranked.account_id) AS activity_matches
FROM ranked ORDER BY place,username,id;
