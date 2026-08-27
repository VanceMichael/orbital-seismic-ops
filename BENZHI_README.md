# BENZHI_README

这是一个生产级 Go 后端服务，用于协调商业发射场地震监测、传感器校准、异常处置与后台任务。

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd . && GOTOOLCHAIN=local go build ./...

# 启动
cd . && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd . && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh orbital-seismic-benzhi-amd64 linux/amd64
./build_benzhi_docker.sh orbital-seismic-benzhi-arm64 linux/arm64
docker run -it orbital-seismic-benzhi-amd64:latest
docker run -it --platform linux/arm64 orbital-seismic-benzhi-arm64:latest
```
