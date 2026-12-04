# syntax=docker/dockerfile:1

# ──────────────────────────────────────────────────────────────
# 1) 빌드 스테이지 — CGO 미사용 정적 바이너리
#    베이스 이미지는 ARG 로 교체 가능(사내 미러 레지스트리 사용 시 --build-arg 로 지정).
# ──────────────────────────────────────────────────────────────
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=alpine:3.22
FROM ${GO_IMAGE} AS builder

WORKDIR /src

# 의존성 캐시 레이어
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bugle ./cmd/bugle

# ──────────────────────────────────────────────────────────────
# 2) 런타임 스테이지
#    - ca-certificates: Slack API HTTPS 호출
#    - tzdata: 서비스 시간대 설정(server_timezone, 설정 화면) 해석용 IANA DB
#    - 템플릿(web/views) · 정적 자원(web/public)은 파일로 읽으므로 함께 복사합니다.
# ──────────────────────────────────────────────────────────────
FROM ${RUNTIME_IMAGE}

RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 bugle
# 환경변수는 BUGLE_CONFIG_PASSPHRASE 하나만 씁니다 — 이미지에 넣지 않고 실행 시 secret 으로 주입합니다.

WORKDIR /app

# 암호화 설정 파일(./data/config.enc.json) 보관 디렉터리. 볼륨으로 마운트하세요.
# 0700: 서버가 데이터 디렉터리 권한이 넓으면 기동을 거부합니다.
RUN mkdir -p /app/data && chown -R bugle:bugle /app && chmod 0700 /app/data
VOLUME ["/app/data"]

COPY --from=builder /out/bugle /app/bugle
COPY --from=builder /src/web/views /app/web/views
COPY --from=builder /src/web/public /app/web/public
# 라이선스 · 서드파티 고지(Apache 2.0 · OFL · MIT 등 고지 의무)
COPY --from=builder /src/LICENSE /src/THIRD_PARTY_NOTICES.md /app/

USER bugle

EXPOSE 4000

ENTRYPOINT ["/app/bugle"]
