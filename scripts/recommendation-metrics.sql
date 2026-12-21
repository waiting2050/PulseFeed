-- MySQL 8.4。默认统计最近七个完整自然日。窗口边界可能截断会话。
-- 测试环境如需计入当天，在同一连接中先 SET @pf_end_day = CURRENT_DATE + INTERVAL 1 DAY;
WITH bounds AS (
 SELECT COALESCE(CAST(@pf_end_day AS DATE), CURRENT_DATE) AS end_day
), per_clip AS (
 SELECT DATE(p.created_at) AS day, p.viewer_id, p.clip_id, c.creator_id,
 SUM(p.event_type='exposed') AS exposures,
 SUM(p.event_type='play') AS starts,
 SUM(p.event_type='complete') AS finishes,
 SUM(p.event_type='skip') AS skips
 FROM pf_play_events p JOIN pf_clips c ON c.id=p.clip_id
 CROSS JOIN bounds
 WHERE p.scene='for-you' AND p.created_at >= end_day - INTERVAL 7 DAY
 AND p.created_at < end_day
 GROUP BY DATE(p.created_at),p.viewer_id,p.clip_id,c.creator_id
), per_creator AS (
 SELECT day, creator_id, SUM(exposures) AS exposures, SUM(starts) AS starts,
 SUM(finishes) AS finishes, SUM(skips) AS skips, SUM(GREATEST(exposures-1,0)) AS repeats
 FROM per_clip GROUP BY day, creator_id
)
SELECT day, SUM(exposures) AS exposures, SUM(starts) AS starts,
 SUM(finishes)/NULLIF(SUM(starts),0) AS completion_rate,
 SUM(skips)/NULLIF(SUM(exposures),0) AS skip_rate,
 SUM(repeats)/NULLIF(SUM(exposures),0) AS repeat_exposure_rate,
 SUM(exposures>0) AS exposed_creators,
 MAX(exposures)/NULLIF(SUM(exposures),0) AS top_creator_share
FROM per_creator GROUP BY day ORDER BY day;
