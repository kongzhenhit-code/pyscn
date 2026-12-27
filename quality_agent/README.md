# Python 代码质量助手

可以直接从命令行生成中文重构清单，也可用 iCode 插件结合源码追问。命令行分析和报告对比不需要模型。以下命令从本仓库根目录运行，示例适用于 macOS 和 Linux。

## 查看最值得先改的函数

使用 Python 3.11 或更新版本。已安装兼容 schema 2 的 pyscn 时可以跳过构建。若使用源码构建，需要 Go 1.26 和 C 工具链。

```sh
make build build-mcp
export PATH="$PWD:$PATH"
python3 quality_agent/review.py quality_agent --top 3
```

将 `quality_agent` 参数换成要评审的 Python 项目目录。每条建议标出路径、行号、函数名、圈复杂度、认知复杂度和嵌套深度。助手按 pyscn 的高、中风险等级排序，同级按这三项指标降序排列。建议来自指标规则，需结合源码复核。

## 只看与基线的差异

在改代码前保存基线，改完后在同一路径、同一版本和配置下再扫一次。以下示例用临时目录保存报告，避免把它们提交到仓库。

```sh
reports=$(mktemp -d)
(cd quality_agent && pyscn analyze --select complexity --json --output - .) > "$reports/before.json"
# 完成待评审的代码改动后再执行下面一行
python3 quality_agent/review.py quality_agent --baseline "$reports/before.json" --top 5
```

若代码含类型重载，请用本仓库同一版本构建的 pyscn 重新扫描基线和当前代码。schema 2 报告会为显式使用 `@overload`、`@typing.overload` 或 `@typing_extensions.overload` 的函数写入 `is_overload: true`。声明仍计入总数，评审时与同名实现分别按源码顺序匹配，增删声明不会移动实现的序号。旧报告和别名装饰器没有标记，仍按普通同名定义处理，混用版本可能导致误报。

对于 [functools 单分派](https://docs.python.org/3/library/functools.html#functools.singledispatch)，多个实现常用同一个函数名 `_`。扫描器能从导入和定义确认分派器时，会为 `@render.register(str)` 或 `@render.register` 配合 `def _(value: str)` 的实现及其嵌套函数写入 `dispatch_key: "render:str"`。比较时按分派器名和类型名区分同名实现，增删或调换注册顺序不会改变其他类型的匹配。

只识别模块中的 `singledispatch` 和顶层类中的 `singledispatchmethod`。类型按源码中的简单名称或 `模块.类型` 匹配。条件绑定、动态类型、联合类型或多重注册等无法确认的写法仍按原顺序处理。缺少标记时不会根据版本号推断注册关系。

比较同一文件中同限定名的多个定义时，如果带角色标记的定义减少、未标记的定义增加，或情况相反，助手会指出文件和函数名并返回 2。比如把 `@overload` 改用导入别名，可能使声明混入普通实现的排序。请先用同一版本重扫两份报告，再核对装饰器与名称绑定。仅增删带标记的声明或访问器不影响其余定义。两边均无标记时仍按源码顺序匹配，重排需人工确认。

顶层类中明确使用 [`@property`](https://docs.python.org/3/library/functions.html#property) 定义的属性，以及同一类中随后使用 `@属性名.getter`、`@属性名.setter` 或 `@属性名.deleter` 的同名方法，会按 `property_role` 分别匹配。方法内的局部函数也保留访问器角色。例如，删除 setter 后，deleter 仍与基线中的 deleter 比较。遇到名称被覆盖、动态绑定或多层装饰器等无法确认的情况，未标记的定义仍按原顺序匹配。旧报告请用同一版本重新扫描后再比较。

以下两种常见的模块初始化写法不会中断属性识别。扫描器会检查导入来源和别名，遇到名称覆盖或无法确认的表达式时仍保守处理。

- [`if TYPE_CHECKING:`](https://docs.python.org/3/library/typing.html#typing.TYPE_CHECKING) 或 `if typing.TYPE_CHECKING:`，仅包含显式导入，没有 `elif` 或 `else` 分支。
- 将 [`logging.getLogger(__name__)`](https://docs.python.org/3/library/logging.html#logger-objects) 的返回值赋给单个变量。

已有两份 JSON 时无需安装 pyscn。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json
```

只列出当前为中高风险、且基线未见或任一指标上升的函数。按相对路径、函数限定名和同名函数在文件中的顺序匹配。改名、移动文件或调整同名定义顺序可能改变匹配结果。“基线未见”不代表一定是新代码。分析失败、存在解析诊断或报告不完整时退出码为 2。成功生成报告时为 0，即使列出了建议。

## 文件改名后继续比较

例如，把 `src/old.py` 移到 `src/new.py` 后，只要函数的限定名保持不变，就可以把旧指标带到新路径。使用两份现成报告时运行以下命令。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --rename src/old.py src/new.py
```

也可以用目录替换 `--report after.json`，并为其他文件重复传入 `--rename 旧路径 新路径`。使用报告中的相对路径。在 Git 工作区中可先用 `git diff --name-status --find-renames --diff-filter=R BASE HEAD` 核对文件路径。[Git 的改名检测](https://git-scm.com/docs/git-diff)依据相似度推断，工具只采用显式传入的映射。

仅改路径、指标不变的函数会从增量清单消失。若指标上升，清单会同时展示原位置、新位置和变化值。每条路径在对应报告中都必须有函数记录，映射必须一一对应。交换路径时需同时提供两个方向。遇到目标冲突或缺少文件记录时，工具会拒绝比较并指出问题。函数改名或同名定义顺序改变仍需人工确认。

## 在 iCode 内交互分析

先准备 `pyscn-mcp`。从本仓库构建后，在同一个终端运行以下命令。将 `project` 换成要评审的目录。安装 ZIP 时把 `plugin` 改为 ZIP 文件的绝对路径。

```sh
plugin="$PWD/quality_agent/icode"
server="$PWD/pyscn-mcp"
project="$PWD"
cd "$project"
icode plugin install "$plugin" --scope workdir --inactive
icode plugin configure kongzhenhit-code/python-quality --scope workdir \
  --bind-input "pyscn=$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$server")"
icode plugin enable kongzhenhit-code/python-quality --scope workdir --select agent/reviewer
icode -a kongzhenhit-code/python-quality:agent/reviewer
```

在 iCode 0.42.0 中核对提示，首次启动按 F4 配置模型。可提问“请找出 src 目录中最值得拆分的三个函数，给出代码位置、重构顺序和需要保留的行为测试”。插件允许通过本地 MCP 分析复杂度、重复代码、类耦合与不可达代码。分析结果和读到的源码可能发给所选模型。需要完全离线时使用命令行模式。

## 验证

```sh
python3 -m unittest discover -s quality_agent -p 'test_*.py' -v
icode plugin validate quality_agent/icode
```
