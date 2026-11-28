-- (선택) 로컬 개발용 메타DB · 서비스 계정을 미리 만드는 SQL
--
-- 공통 설치 표준: 서비스 계정은 DML(SELECT · INSERT · UPDATE · DELETE)만 가지고,
-- DB · 스키마 생성은 Setup 위저드에 입력하는 "설치 계정"(로컬은 root)이 합니다.
--
-- 보통은 이 파일 없이 Setup 에서
--   설치 계정 = root, [서비스 계정이 없으면 만들고 DML 권한 부여] 체크
-- 로 끝납니다. 설치 계정을 쓰지 않고 진행하고 싶을 때만 root 로 먼저 실행하세요.
-- (그 경우 스키마는 DBA 가 migrations/0001_init.sql 을 먼저 반영해야 합니다 — 서비스 계정에 DDL 권한이 없으므로)
CREATE DATABASE IF NOT EXISTS harbinger DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci;
CREATE USER IF NOT EXISTS 'harbinger'@'%' IDENTIFIED BY 'harbinger';
CREATE USER IF NOT EXISTS 'harbinger'@'localhost' IDENTIFIED BY 'harbinger';
GRANT SELECT, INSERT, UPDATE, DELETE ON harbinger.* TO 'harbinger'@'%';
GRANT SELECT, INSERT, UPDATE, DELETE ON harbinger.* TO 'harbinger'@'localhost';
FLUSH PRIVILEGES;
