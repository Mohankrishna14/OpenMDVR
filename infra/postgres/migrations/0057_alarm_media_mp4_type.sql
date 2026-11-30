-- 0057_alarm_media_mp4_type.sql
--
-- The first version of the alarm media feature labelled every camera video
-- "video/h264". The MC202 actually sends MP4 files, which browsers play, so
-- re-label the ones already stored by looking at the file itself (an MP4
-- starts with an "ftyp" box at byte 5). New uploads are classified by the
-- device server.
UPDATE alarm_media
   SET content_type = 'video/mp4'
 WHERE kind = 'video'
   AND content_type <> 'video/mp4'
   AND substring(data FROM 5 FOR 4) = '\x66747970'::bytea;
