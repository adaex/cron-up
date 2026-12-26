# cron-up

仅在用户指定的 Mac mini 安装、升级、使用或验收 cron-up。操作前先检查主机名，目标不明确或不符时先说明范围冲突。即使要求升级所有机器也只处理指定的 Mac mini。其他机器可读写源码和运行隔离测试

开发前阅读 [CONTRIBUTING.md](CONTRIBUTING.md)，产品行为见 [README.md](README.md)。行为变更同步更新测试与对应文档。测试不得访问真实任务、终端或 launchd 服务，不在公开仓库记录个人主机名、路径和任务内容
