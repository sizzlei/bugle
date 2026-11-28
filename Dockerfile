# syntax=docker/dockerfile:1

# ──────────────────────────────────────────────────────────────
# 1) 빌드 스테이지 — CGO 미사용 정적 바이너리
#    베이스 이미지는 ARG 로 교체 가능(사내 미러 레지스트리 사용 시 --build-arg 로 지정).
# ──────────────────────────────────────────────────────────────
ARG GO_IMAGE=golang:1.25-alpine
ARG RUNTIME_IMAGE=alpine:3.22
FROM ${GO_IMAGE} AS builder

WORKDIR /src

# 의존성 캐시 레이어
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/harbinger .

# ──────────────────────────────────────────────────────────────
# 2) 런타임 스테이지
#    - ca-certificates: Slack API HTTPS 호출
#    - tzdata: HARBINGER_TIMEZONE(기본 Asia/Seoul)
#    - 템플릿(web/views) · 정적 자원(web/public)은 파일로 읽으므로 함께 복사합니다.
# ──────────────────────────────────────────────────────────────
FROM ${RUNTIME_IMAGE}

RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 harbinger
ENV TZ=Asia/Seoul \
    HARBINGER_TIMEZONE=Asia/Seoul

WORKDIR /app

# 암호화 설정 파일(./data/config.enc.json) 보관 디렉터리. 볼륨으로 마운트하세요.
RUN mkdir -p /app/data && chown -R harbinger:harbinger /app
VOLUME ["/app/data"]

COPY --from=builder /out/harbinger /app/harbinger
COPY --from=builder /src/web/views /app/web/views
COPY --from=builder /src/web/public /app/web/public

USER harbinger

EXPOSE 4000

ENTRYPOINT ["/app/harbinger"]
