# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

危险品舱位只剩一个名额时，两份已完成申报且货值相同的订舱申请会让较晚完成申报的申请优先，较早完成的申请反而进入候补。请修复这个问题，使同价申请按申报完成时间从早到晚分配，同时保持货值优先、舱位配额和锂电功率约束的现有行为。

## 含 Bug 版本

- 仓库：vance1028/iceway-01
- 仓库地址：https://github.com/vance1028/iceway-01.git
- parent SHA：069f87d38aae696e6b4b058e5d1116ba8d4e11b8

## 复现步骤

```bash
git clone -- https://github.com/vance1028/iceway-01.git bug-repro
cd bug-repro
git checkout --detach 069f87d38aae696e6b4b058e5d1116ba8d4e11b8
go test ./internal/app -run TestAllocate_EqualValueTieBreak -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/app -run TestAllocate_EqualValueTieBreak -count=1 -v
=== RUN   TestAllocate_EqualValueTieBreak
    service_test.go:155: expected early to win tie, got [late]
--- FAIL: TestAllocate_EqualValueTieBreak (0.00s)
FAIL
FAIL	arcticexpress/internal/app	0.002s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/app -run TestAllocate_EqualValueTieBreak -count=1 -v
=== RUN   TestAllocate_EqualValueTieBreak
    service_test.go:155: expected early to win tie, got [late]
--- FAIL: TestAllocate_EqualValueTieBreak (0.01s)
FAIL
FAIL	arcticexpress/internal/app	0.093s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

定向测试证明同价申请由较早完成申报者优先；internal/app 相关测试和 go test ./... 全部通过；构建与 vet 通过，既有货值排序和配额约束无回归。
