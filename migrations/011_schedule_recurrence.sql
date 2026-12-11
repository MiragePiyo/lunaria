-- 011: repeating schedules. No schema change.
-- Repeating rows use the cron and timezone columns from 009.
-- Existing one-shot rows of a deployment are converted by hand; this file does not touch rows.

select 1;
