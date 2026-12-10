# 项目协作规则

## 构建与发布

- 用户要求 Windows x64、amd64、EXE 或安装包时，在本机 Apple Silicon Mac 用 llvm-mingw 交叉编译、MyGo 和 NSIS 打包，并用 Wine 静默安装和实测转换。交付 `app/dist/v<版本>/` 中的安装器和 SHA-256。[项目构建技能](.agents/skills/project-build/SKILL.md)
- 用户同时要求提交、推送、打标签或发 Release 时，使用英文提交信息、注释标签和发布说明。把已通过 Wine 验证的同一份 EXE 上传到 GitHub Release，核对远端文件摘要。
- 发布前确认客户端的检查更新仍能发现本版：GitHub 的 Latest 必须指向带有各平台签名更新清单和归档的那个标签。只上传安装器而保留旧 Latest，会让旧客户端一直显示已是最新。[签名更新与 Latest](.agents/skills/project-build/references/platform-updates.md)
- macOS 包、签名自动更新和 GitHub Actions 托管构建按用户明确指定的目标执行。普通功能开发继续沿用仓库的 CI。
