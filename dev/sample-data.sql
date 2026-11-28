-- 로컬 개발용 샘플 데이터 — Setup 완료(스키마 생성 + 초기 관리자 등록) 뒤에 1회 반영합니다.
--
--   mysql -h 127.0.0.1 -u root -p harbinger < dev/sample-data.sql
--   (서비스 계정으로 실행해도 됩니다 — DML 만 씁니다)
--
-- 들어가는 것
--   * 시스템 봇(id=1) — 토큰은 가짜 값입니다. 실제 Slack 으로 보내 보려면 [Slack 봇] 화면에서 xoxb 토큰으로 바꾸세요.
--     가짜 토큰으로 발송하면 notice_history 에 FAILED(invalid_auth) 로 남아 실패 추적 화면을 확인할 수 있습니다.
--     평문으로 넣어도 다음 기동 때 앱이 마스터 키로 암호화해 다시 저장합니다(enc:v1:...).
--   * 템플릿 1개(Block Kit), 채널 2개, 채널 그룹 1개(두 채널 매핑)
--   * 오늘부터 7일간 매일 09:00 발송 공지 1개
--
-- created_id 는 Setup 에서 만든 초기 관리자(가장 작은 id 의 ADMIN)로 채웁니다.

SET @admin_id = (SELECT MIN(id) FROM users WHERE privileges_type = 'ADMIN');
SET @admin_id = IFNULL(@admin_id, 1);

INSERT INTO slackbot_config (id, bot_name, bot_token, created_id)
VALUES (1, 'harbinger-system-bot', 'xoxb-local-dev-dummy-token', @admin_id)
ON DUPLICATE KEY UPDATE bot_name = VALUES(bot_name);

INSERT INTO templates (template_name, template_contents, created_id)
VALUES ('기본 공지', '[
  {"type": "header", "text": {"type": "plain_text", "text": "<title>"}},
  {"type": "section", "text": {"type": "mrkdwn", "text": "<content>"}},
  {"type": "context", "elements": [{"type": "mrkdwn", "text": "<refer>"}]}
]', @admin_id)
ON DUPLICATE KEY UPDATE template_contents = VALUES(template_contents);

INSERT INTO channel_details (channel_name, channel_id, created_id) VALUES
  ('dev-notice', 'C0000000001', @admin_id),
  ('dev-notice-2', 'C0000000002', @admin_id)
ON DUPLICATE KEY UPDATE channel_name = VALUES(channel_name);

INSERT INTO channel_groups (channel_group_name, channel_group_desc, created_id)
VALUES ('개발 공지 그룹', '로컬 개발용 샘플 그룹', @admin_id)
ON DUPLICATE KEY UPDATE channel_group_desc = VALUES(channel_group_desc);

INSERT IGNORE INTO channel_group_mapping (channel_group_id, channel_id, created_id)
SELECT g.id, d.id, @admin_id
FROM channel_groups g
JOIN channel_details d ON d.channel_name IN ('dev-notice', 'dev-notice-2')
WHERE g.channel_group_name = '개발 공지 그룹';

INSERT INTO notice_schedules
  (notice_title, template_id, message_type, channel_group_id, notice_start_de, notice_end_de,
   notice_time, notice_interval, here_yn, channel_yn, notice_contents, slackbot_id, created_id)
SELECT '샘플 정기 공지', t.id, 'ATTACHMENT', g.id, CURDATE(), DATE_ADD(CURDATE(), INTERVAL 7 DAY),
       '09:00:00', '1', 0, 0,
       '{"title":"샘플 공지","content":"- 로컬 개발 환경에서 보낸 공지입니다.\\n- 발송 결과는 [발송 이력]에서 확인하세요.","refer":"Harbinger dev"}',
       1, @admin_id
FROM templates t, channel_groups g
WHERE t.template_name = '기본 공지' AND g.channel_group_name = '개발 공지 그룹'
  AND NOT EXISTS (SELECT 1 FROM notice_schedules WHERE notice_title = '샘플 정기 공지');
