-- MySQL 8.4。按事件发生日和作品去重，窗口边界可能截断会话。
WITH per_clip AS (
 SELECT DATE(p.created_at) AS day, p.viewer_id, p.clip_id, c.creator_id,
 SUM(p.event_type='exposed') AS exposures,
 SUM(p.event_type='play') AS starts,
 SUM(p.event_type='complete') AS finishes,
 SUM(p.event_type='skip') AS skips
 FROM pf_play_events p JOIN pf_clips c ON c.id=p.clip_id
 WHERE p.scene='for-you' AND p.created_at >= CURRENT_DATE - INTERVAL 7 DAY
 AND p.created_at < CURRENT_DATE
 GROUP BY DATE(p.created_at),p.viewer_id,p.clip_id,c.creator_id
)
SELECT day, SUM(exposures) AS exposures, SUM(starts) AS starts,
 SUM(finishes)/NULLIF(SUM(starts),0) AS completion_rate,
 SUM(skips)/NULLIF(SUM(exposures),0) AS skip_rate,
 SUM(GREATEST(exposures-1,0))/NULLIF(SUM(exposures),0) AS repeat_exposure_rate,
 COUNT(DISTINCT IF(exposures>0,creator_id,NULL)) AS exposed_creators
FROM per_clip GROUP BY day ORDER BY day;
