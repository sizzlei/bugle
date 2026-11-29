-- Harbinger 메타DB 스키마 (신규 설치 1회용)
--
-- 원본: 운영 DB export (2026-11-28, MySQL 8.0) 에서 테이블 정의만 추출했습니다.
-- 이관 시 변경:
--   * CREATE TABLE IF NOT EXISTS — Setup 위저드가 빈 DB 에 자동 실행해도, DBA 가 수동 반영해도 같은 결과
--   * AUTO_INCREMENT 시작값 제거
--   * users.otp_code varchar(50) → varchar(255) : AES-256-GCM 암호문(base64) 저장
--   * system_settings 추가 : 설치 표준의 마스터 키(lpp:v1) · 운영 설정값 보관용 키-값 테이블
--   * users.login_fail_count · locked_yn 추가 : 연속 로그인 실패 잠금
--   * users.enroll_code · enroll_code_expire_dt · enroll_code_fail_count 추가 : 관리자 발급 1회용 OTP 등록 코드
--   * audit_logs 추가 : 감사 로그
--   (아직 배포 전이라 변경은 모두 이 파일에 반영합니다 — 별도 ALTER 파일 없음)
--
-- 테이블 생성 순서는 FK 참조 순서(slackbot_config · templates · channel_groups → notice_schedules)와 무관하게
-- 실행되도록 FOREIGN_KEY_CHECKS 를 잠시 끕니다.

SET NAMES utf8mb4;
SET @OLD_FOREIGN_KEY_CHECKS = @@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS = 0;

--
-- Table structure for table `audit_logs`
--

CREATE TABLE IF NOT EXISTS `audit_logs` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '감사 로그 ID',
  `action_type` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '행위 유형 (LOGIN_SUCCESS · SETTING_UPDATE 등)',
  `target_type` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '대상 유형 (USER · SETTING · BOT 등)',
  `target_id` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '대상 ID',
  `detail_contents` varchar(1000) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '상세 내용 (비밀값 미포함)',
  `client_ip` varchar(45) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '요청 IP',
  `created_id` bigint unsigned DEFAULT NULL COMMENT '행위자 ID (users.id, 로그인 전 · 시스템은 NULL)',
  `created_email` varchar(150) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '행위자 이메일 (기록 시점 값)',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  PRIMARY KEY (`id`) USING BTREE,
  KEY `idx_audit_logs_01` (`created_at`) USING BTREE,
  KEY `idx_audit_logs_02` (`action_type`,`created_at`) USING BTREE,
  KEY `idx_audit_logs_03` (`created_id`,`created_at`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='감사 로그 (추가 전용 — 수정하지 않으므로 updated_at 없음)';

--
-- Table structure for table `channel_details`
--

CREATE TABLE IF NOT EXISTS `channel_details` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '채널 ID',
  `channel_name` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '채널 명',
  `channel_id` varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '채널 Slack id',
  `created_id` bigint NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE,
  UNIQUE KEY `udx_channel_details_01` (`channel_name`) USING BTREE,
  UNIQUE KEY `udx_channel_details_02` (`channel_id`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='채널 상세 정보';

--
-- Table structure for table `channel_group_mapping`
--

CREATE TABLE IF NOT EXISTS `channel_group_mapping` (
  `channel_group_id` bigint unsigned NOT NULL COMMENT '채널 그룹 ID(channel_groups.id)',
  `channel_id` bigint unsigned NOT NULL COMMENT '채널 ID(channel_details.id)',
  `created_id` int NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  PRIMARY KEY (`channel_group_id`,`channel_id`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='채널 그룹 맵핑 정보';

--
-- Table structure for table `channel_groups`
--

CREATE TABLE IF NOT EXISTS `channel_groups` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '채널 그룹 ID',
  `channel_group_name` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '채널 그룹 명',
  `channel_group_desc` varchar(300) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '채널 그룹 설명',
  `created_id` bigint unsigned NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE,
  UNIQUE KEY `udx_channel_groups_01` (`channel_group_name`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='채널 그룹 정보';

--
-- Table structure for table `fiber_sessions`
--

CREATE TABLE IF NOT EXISTS `fiber_sessions` (
  `k` varchar(64) CHARACTER SET utf8mb3 COLLATE utf8mb3_general_ci NOT NULL DEFAULT '',
  `v` blob NOT NULL,
  `e` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`k`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3 ROW_FORMAT=DYNAMIC;

--
-- Table structure for table `notice_history`
--

CREATE TABLE IF NOT EXISTS `notice_history` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '이력 ID',
  `notice_schedule_id` bigint unsigned NOT NULL COMMENT '공지 ID(notice_schedules.id)',
  `channel_id` varchar(64) COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '채널 ID',
  `channel_name` varchar(255) COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '채널 명',
  `hist_status` varchar(30) COLLATE utf8mb4_general_ci NOT NULL DEFAULT 'SUCCESS' COMMENT '이력 상태',
  `error_message` text COLLATE utf8mb4_general_ci COMMENT '에러 메세지',
  `send_contents` text COLLATE utf8mb4_general_ci COMMENT '발송 내용',
  `send_channel_ids` varchar(1000) COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '발송 대상 채널',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  PRIMARY KEY (`id`),
  KEY `idx_notice_history_02` (`notice_schedule_id`,`created_at`),
  KEY `idx_notice_history_03` (`notice_schedule_id`,`hist_status`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='공지사항 발송 이력';

--
-- Table structure for table `notice_schedules`
--

CREATE TABLE IF NOT EXISTS `notice_schedules` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '공지 스케줄 ID',
  `notice_title` varchar(200) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '공지 제목',
  `template_id` bigint unsigned NOT NULL COMMENT '템플릿 ID(templates.id)',
  `message_type` varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL DEFAULT 'ATTACHMENT',
  `channel_group_id` bigint unsigned NOT NULL COMMENT '채널 그룹 ID(chnnel_groups.id)',
  `notice_start_de` date NOT NULL COMMENT '공지 시작 일',
  `notice_end_de` date NOT NULL COMMENT '공지 종료 일',
  `notice_time` time NOT NULL COMMENT '공지 시간',
  `notice_interval` varchar(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '공지 간격',
  `here_yn` tinyint(1) NOT NULL DEFAULT '0' COMMENT '채널내 온라인 대상자 호출 여부',
  `channel_yn` tinyint(1) NOT NULL DEFAULT '0' COMMENT '채널 사용자 전체 호출 여부',
  `notice_contents` text CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '공지 내용',
  `slackbot_id` bigint unsigned NOT NULL COMMENT '슬랙봇 ID(slackbot_config.id)',
  `created_id` bigint NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE,
  KEY `idx_notice_schedules_01` (`notice_end_de`) USING BTREE,
  KEY `fk_notice_schedules_01` (`slackbot_id`) USING BTREE,
  KEY `fk_notice_schedules_02` (`template_id`) USING BTREE,
  KEY `fk_notice_schedules_03` (`channel_group_id`) USING BTREE,
  CONSTRAINT `fk_notice_schedules_01` FOREIGN KEY (`slackbot_id`) REFERENCES `slackbot_config` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_notice_schedules_02` FOREIGN KEY (`template_id`) REFERENCES `templates` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_notice_schedules_03` FOREIGN KEY (`channel_group_id`) REFERENCES `channel_groups` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='공지 내용 및 스케줄 정보';

--
-- Table structure for table `slackbot_config`
--

CREATE TABLE IF NOT EXISTS `slackbot_config` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '봇 ID',
  `bot_name` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '봇 이름',
  `bot_token` varchar(300) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '봇 Token (AES-256-GCM 암호화 저장)',
  `created_id` int NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='Slack 봇 정보';

--
-- Table structure for table `system_settings`
--

CREATE TABLE IF NOT EXISTS `system_settings` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '설정 ID',
  `config_key` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '설정 키',
  `config_value` text CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci COMMENT '설정 값 (민감 값은 암호화 저장)',
  `config_desc` varchar(300) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '설정 설명',
  `created_id` bigint unsigned DEFAULT NULL COMMENT '생성자 ID (시스템 생성은 NULL)',
  `updated_by` bigint unsigned DEFAULT NULL COMMENT '수정자 ID (논리상 users.id 참조, 시스템 수정은 NULL)',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE,
  UNIQUE KEY `udx_system_settings_01` (`config_key`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='시스템 설정 정보 (encryption_key: 패스프레이즈로 감싼 데이터 암호화 마스터 키)';

--
-- Table structure for table `templates`
--

CREATE TABLE IF NOT EXISTS `templates` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '템플릭 ID',
  `template_name` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '템플릭 명',
  `template_contents` text CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '탬플릿 내용',
  `created_id` bigint unsigned NOT NULL COMMENT '생성자 ID',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  PRIMARY KEY (`id`) USING BTREE,
  UNIQUE KEY `udx_templates_01` (`template_name`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='템플릿 정보';

--
-- Table structure for table `users`
--

CREATE TABLE IF NOT EXISTS `users` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '사용자 ID',
  `user_name` varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '사용자 이름',
  `email` varchar(150) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '이메일',
  `organization` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT '사용자 조직',
  `otp_code` varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT 'TOTP 비밀키 (AES-256-GCM 암호화 저장, 이관 전 평문 값은 기동 시 재암호화)',
  `privileges_type` char(5) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '권한 유형 (ADMIN / USERS)',
  `last_login_dt` datetime DEFAULT NULL COMMENT '마지막 로그인 일시',
  `verify_yn` tinyint(1) NOT NULL DEFAULT '0' COMMENT '관리자 승인 여부',
  `use_yn` tinyint(1) NOT NULL DEFAULT '1' COMMENT '사용 여부 (0=비활성 계정, 로그인 차단)',
  `delete_yn` tinyint(1) NOT NULL DEFAULT '0' COMMENT '삭제(익명화) 여부 (1=개인정보 삭제 완료, 관리 목록에서 숨김)',
  `login_fail_count` int unsigned NOT NULL DEFAULT '0' COMMENT '연속 로그인(OTP) 실패 횟수 (성공 시 0)',
  `locked_yn` tinyint(1) NOT NULL DEFAULT '0' COMMENT '로그인 잠금 여부 (1=연속 실패 초과로 잠김, 관리자가 해제)',
  `enroll_code` varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci DEFAULT NULL COMMENT 'OTP 등록 코드 해시 (SHA-256 hex, 원문 미저장 · 사용하면 NULL)',
  `enroll_code_expire_dt` datetime DEFAULT NULL COMMENT 'OTP 등록 코드 만료 일시 (연속 실패 초과 시 즉시 만료)',
  `enroll_code_fail_count` int unsigned NOT NULL DEFAULT '0' COMMENT 'OTP 등록 코드 연속 실패 횟수',
  `updated_by` bigint unsigned DEFAULT NULL COMMENT '수정자 ID (논리상 users.id 참조)',
  `created_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '생성 일시',
  `updated_at` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '수정 일시',
  `theme_pref` varchar(10) COLLATE utf8mb4_general_ci NOT NULL DEFAULT 'light' COMMENT '테마 (light|dark)',
  PRIMARY KEY (`id`) USING BTREE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci ROW_FORMAT=DYNAMIC COMMENT='사용자 정보';

SET FOREIGN_KEY_CHECKS = @OLD_FOREIGN_KEY_CHECKS;
