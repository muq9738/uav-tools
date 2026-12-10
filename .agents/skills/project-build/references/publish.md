# 发布本机安装器

本流程适用于用户已要求发布 GitHub Release、交付物为 Windows x64 安装器的情况。上传来源是本次 Wine 验收通过的 `app/dist/v<版本>/`。签名自动更新有独立的清单和归档格式。[签名更新流程](platform-updates.md)

## 版本提交和标签

核对版本、英文更新记录、工作区改动及远端标签。在本机验收完成后，只暂存本次发布涉及的源码。构建输出和调试目录通过 Release 交付。仓库的 `push` 工作流匹配 `main` 和 `v*`；对于拟在本机完整构建和验证的版本提交，在英文提交信息中加入 GitHub 的 `[skip ci]` 标记，避免重复托管构建。常规开发提交沿用原有检查。[GitHub Actions 跳过工作流说明](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/skip-workflow-runs)

```bash
version=$(python3 -c 'import json; print(json.load(open("app/mygo.json"))["version"])')
tag="v$version"
dist="app/dist/$tag"
installer="$dist/osgb-tiles-setup-$version-amd64.exe"
git diff --cached --check
git commit -m "Release $tag for Windows x64 [skip ci]"
git tag -a "$tag" -m "Release $tag for Windows x64"
git push --atomic github main "refs/tags/$tag"
```

已推送的标签先核对 `git rev-parse "$tag^{commit}"` 和远端标签指向。两者与构建源码一致时直接复用标签，继续上传。若旧流程已经为同一个标签启动了会覆盖安装器的构建，先定位并停止这次本地发布产生的重复运行。

## 上传和公开

`notes` 指向本次发布的英文说明文件。说明适用平台、实际验证范围、已知功能限制，以及是否提供自动更新。校验源目录中的文件，在草稿中上传同一份 EXE 和摘要。

```bash
repo=muq9738/uav-tools
(cd "$dist" && shasum -a 256 -c SHA256SUMS)
gh release create "$tag" --repo "$repo" --verify-tag --draft --latest=false \
  --title "$tag" --notes-file "$notes"
gh release upload "$tag" "$installer" "$dist/SHA256SUMS" --repo "$repo"
gh release view "$tag" --repo "$repo" --json isDraft,assets \
  --jq '.assets[] | {name, size, state, digest}'
```

已有本次草稿时复用它。重试先比较已上传文件的 `digest` 和本机摘要，相同文件无需再传。确认资产状态均为 `uploaded`，字节数与本机一致，`digest` 与各自的 SHA-256 相符，再公开发布。发布本版 Signed 更新时，同时上传两个平台的归档和清单，并用 `--clobber` 刷新包含全部产物的 `SHA256SUMS`。

```bash
gh release edit "$tag" --repo "$repo" --draft=false --latest
gh release view "$tag" --repo "$repo" --json url,isDraft,isPrerelease,assets
gh api "repos/$repo/releases/latest" --jq .tag_name
for m in update-windows-amd64.json update-darwin-arm64.json; do
  curl -fsSL -o /dev/null -w "%{http_code} $m\n" "https://github.com/$repo/releases/latest/download/$m"
done
```

只发安装器的 Release 是否设为 Latest，取决于客户端如何取更新：客户端读的是 `releases/latest/download/update-<platform>.json`。若 Latest 停在旧版本，新版本永远不会被提示，界面上继续显示旧版已是最新。因此本项目的 Windows 安装器发布也要让 Latest 指向本标签，并且 Latest 必须同时带有每个平台客户端所需的两份签名清单与归档。

先用[本机签名打包](../references/platform-updates.md)生成清单和归档，再上传、核对、切 Latest，最后用 `/releases/latest/download/` 和一次真实升级演练确认客户端能发现本版。只有本版确实不发布某平台更新时（例如只发 Windows、macOS 暂无对应归档），才保留旧 Latest，并在交付说明中明确指出该平台的检查更新不会提示本版。
