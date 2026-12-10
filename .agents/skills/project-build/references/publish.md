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

已有本次草稿时复用它。重试先比较已上传文件的 `digest` 和本机摘要，相同文件无需再传。确认两项资产状态均为 `uploaded`，字节数与本机一致，`digest` 与各自的 SHA-256 相符，再公开发布。

```bash
gh release edit "$tag" --repo "$repo" --draft=false --latest=false
gh release view "$tag" --repo "$repo" --json url,isDraft,isPrerelease,assets
gh api "repos/$repo/releases/latest" --jq .tag_name
```

只发安装器时使用公开的普通 Release，并保留上一个有完整签名更新清单的版本作为 Latest。客户端从 `releases/latest/download` 获取这些清单。给用户对应标签的 Release 链接和 EXE 直链。
