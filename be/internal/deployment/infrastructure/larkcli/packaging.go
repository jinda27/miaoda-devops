package larkcli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func (c *Client) PackagingEnvironment(dir, profile, branch string) ([]string, error) {
	binary, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("应用打包需要 Git，请先安装")
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return nil, err
	}
	env, err := c.ScopedEnvironment(dir, profile)
	if err != nil {
		return nil, err
	}
	// 所有打包组件及 CLI 回退都通过同一 Git 入口拉取源码。
	if err := os.WriteFile(filepath.Join(dir, "bin", "git"), []byte(packagingGitShim), 0700); err != nil {
		return nil, err
	}
	return append(env, "PLATFORM_GIT_BINARY="+filepath.ToSlash(binary), "PLATFORM_SOURCE_BRANCH="+branch), nil
}

const packagingGitShim = `#!/usr/bin/env bash
set -euo pipefail
# 非拉取命令原样交给真实 Git。
if [[ "${1:-}" != clone ]]; then
  exec "$PLATFORM_GIT_BINARY" "$@"
fi
shift
args=("$@")
expect_branch=false
# 禁止旧组件显式切换到其他代码分支。
for arg in "$@"; do
  if [[ "$expect_branch" == true ]]; then
    if [[ "$arg" != "$PLATFORM_SOURCE_BRANCH" ]]; then
      echo "应用打包只允许代码分支 $PLATFORM_SOURCE_BRANCH。" >&2
      exit 1
    fi
    expect_branch=false
    continue
  fi
  case "$arg" in
    --) break ;;
    --branch|-b) expect_branch=true ;;
    --branch=*|-b?*)
      branch="${arg#--branch=}"
      branch="${branch#-b}"
      # 已指定的分支必须与平台策略一致。
      if [[ "$branch" != "$PLATFORM_SOURCE_BRANCH" ]]; then
        echo "应用打包只允许代码分支 $PLATFORM_SOURCE_BRANCH。" >&2
        exit 1
      fi
      ;;
  esac
done
echo "应用打包源码分支：$PLATFORM_SOURCE_BRANCH" >&2
exec "$PLATFORM_GIT_BINARY" clone --single-branch "--branch=$PLATFORM_SOURCE_BRANCH" "${args[@]}"
`
