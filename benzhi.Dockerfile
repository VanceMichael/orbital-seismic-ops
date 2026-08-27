# 官方 Go 镜像，自带完整工具链
FROM golang:1.25.7

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# 预编译一次，把编译缓存留在镜像里（不影响源码，模型仍可自由修改）
RUN go build ./...

CMD ["bash"]
