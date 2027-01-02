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

目录评审会显式指定 `--min-complexity 1`，保留项目的文件排除规则和风险阈值。若项目设置了 `report_unchanged = false` 且汇总显示确实缺行，助手会追加 `--report-unchanged` 重扫一次。直接运行 `pyscn analyze` 且省略开关时，仍沿用项目配置。

## 只看与基线的差异

在改代码前保存基线，改完后在同一路径、同一版本和配置下再扫一次。以下示例使用本仓库构建的 pyscn。旧版若不支持 `--report-unchanged`，请确认项目的 `report_unchanged` 为 `true`，并在保存基线时省略该开关。

```sh
reports=$(mktemp -d)
(cd quality_agent && pyscn analyze --select complexity --min-complexity 1 --report-unchanged --json --output - .) > "$reports/before.json"
# 完成待评审的代码改动后再执行下面一行
python3 quality_agent/review.py quality_agent --baseline "$reports/before.json" --top 5
```

已有两份 JSON 时无需安装 pyscn。

比较时会核对两份报告都记录的风险阈值，范围包括 `low_threshold`、`medium_threshold`、`cognitive_complexity_threshold` 和 `nesting_depth_threshold`。例如，圈复杂度从 19 升到 20 时，若同时把中风险上限从 19 改成 22，同一个函数的评级可能从高风险变为中风险。助手会列出阈值差异并返回 2。若项目确实更新了标准，请用新阈值重新扫描两个版本。

如果两份报告都记录了 `recursive`，助手也会核对递归设置。设置不同时返回 2，请使用一致的设置重新扫描两个版本。助手不会根据函数记录的增删推断扫描范围变化。

助手从 `complexity.config` 和 `complexity.request` 读取上述设置。出现非法值或同一报告的两处记录不一致时也会返回 2。旧报告缺少的设置不参与核对。

比较前请确认两次扫描采用相同的计数规则。两种规则分别核对，各自的版本是正整数，与软件版本和报告格式版本无关。

- `complexity.cyclomatic_revision` 标记圈复杂度计数规则。例如，推导式中的 `if a if b` 应计为两次判断，早期版本可能只计最后一次。
- `complexity.nesting_revision` 标记嵌套深度计数规则。例如，`return [sum(v for v in row) for row in rows]` 中，列表推导式包含生成器表达式，嵌套深度为 2。旧扫描器可能报告 0。即使圈复杂度完全相同，两次扫描也可能得出不同的风险等级。

只要有一种规则的版本不同，或仅一份报告记录了该版本，评审就返回 2。请用同一版本的扫描器重新扫描两份代码。如果两份报告都缺少某种标记，仍可比较，但助手无法核对这一项。单独读取旧报告不受影响。

新版扫描器在 `complexity.file_selection_fingerprint` 中记录生效的文件包含和排除规则摘要。两份报告都提供该字段时，若摘要不同，助手会停止比较并返回 2。即使两套规则目前选中了相同文件，也请先统一规则再重新扫描。旧报告缺少此项时，可与使用常规筛选规则的 `v1:` 报告比较，但无法核对筛选规则。

当扫描器显式选取默认跳过的 `build`、`dist`、`venv` 或 `env` 源码目录时，摘要前缀为 `v2:`。例如，在 `[analysis]` 下设置 `include_patterns = ["**/*.py", "pkg/engine/build/builder.py"]` 可单独加入该源文件。早期版本即使配置完全相同也可能跳过这个目录。因此，只要任一侧使用 `v2:`，另一侧也须有相同的完整摘要。

当两份报告都含有 `complexity.scan_inputs` 时，助手还会核对筛选根的位置和显式传给扫描器的目录、文件入口。把整个目录换成其中一个文件、少传一个入口或改变筛选根时，助手会停止比较并返回 2。扫描同一目录时，正常删除其中的文件不影响入口。若一份旧报告没有清单，助手仍允许比较，需要自行核对入口。清单格式错误或版本未知时，即使只读一份报告也会返回 2。

版本 1 使用小写 SHA-256 摘要。路径以斜杠分隔并按 UTF-8 编码。`anchor` 记录筛选根相对于所有入口和筛选根最近公共目录的位置。`directories` 和 `files` 分别记录相对于筛选根的显式目录和文件，摘要各自排序并去重。请确认两次扫描针对同一逻辑项目。两个子项目即使各有项目标记，相对各自根目录的入口也可能同为 `.`。如果只能从入口推断根目录、显式文件位于筛选根之外或使用自定义文件读取器，扫描器可能省略这份清单。此时请自行核对扫描范围。

改名的显式文件可通过 `--rename` 同步对应，其他入口仍须一致。在项目外调用时，`file_aliases` 可将报告中清理后的文件路径摘要直接对应到 `files` 里的入口摘要。只查一次对应关系，不按路径后缀推断，也不把目录内函数的位置当成显式入口。如果文件已有路径别名，请按报告中的别名传入改名前后的路径。仅与别名目标同名的目录内文件无法证明入口改名。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json
```

助手会核对当前报告和基线报告中的函数总数与明细条数。总数包括模块记录，类作用域另计。若过滤导致明细缺失，助手会以退出码 2 停止评审，避免漏报或把已有函数标成“基线未见”。请用 `--min-complexity 1` 和 `[complexity]` 下的 `report_unchanged = true` 重新生成完整报告。没有提供汇总计数的报告默认仍可读取，但无法核对条数。

如果 CI 传输报告时可能丢失汇总，可在评审命令上加 `--require-counts`。当前报告和基线各自都要在 `summary` 或 `complexity.summary` 中提供 `total_functions` 或 `functions_parsed`。明示的零条记录有效。任一侧缺失计数时，助手会指出是哪份报告，返回 2 且不输出通过结果。该选项只核对明细条数，无法证明扫描覆盖了每个预期文件。

```sh
python3 quality_agent/review.py --baseline before.json --report after.json --require-counts --fail-on high --json
```

只列出当前为中高风险、且基线未见或任一指标上升的函数。按相对路径、函数限定名和同名函数在文件中的顺序匹配。改名、移动文件或调整同名定义顺序可能改变匹配结果。“基线未见”不代表一定是新代码。分析失败、存在解析诊断或报告不完整时退出码为 2。成功生成报告时为 0，即使列出了建议。

## 直接比较两个工作目录

如果修改前后的代码位于不同的工作目录，用一条命令重新扫描两侧，无需先保存 JSON。例如，比较两个检出目录并跟踪改名的文件。

```sh
python3 quality_agent/review.py ../shop-current --baseline-dir ../shop-before \
  --rename pricing/fee.py billing/fee.py
```

两侧都从各自目录的根开始扫描，路径按本机规则解释。助手先从当前环境的 PATH 定位一次 `pyscn`，两次扫描使用同一可执行文件。每个目录仍使用自己的项目配置，请确认阈值和筛选范围一致。目录不存在、扫描失败或报告无效时，错误会指出出问题的一侧，命令返回 2。

`--baseline-dir` 需要当前目录，不能和 `--baseline`、`--report`、`--baseline-path-style` 或 `--report-path-style` 同用。两次扫描按顺序进行，请在扫描完成前保持两个目录的内容不变。

## 在不同系统之间比较报告

如果基线由 Windows 扫描，当前报告来自 Linux 或 macOS，按生成报告时使用的路径风格分别指定参数。

```sh
python3 quality_agent/review.py --report after.json --report-path-style posix \
  --baseline before.json --baseline-path-style windows
```

此时基线中的 `src\app.py` 和当前报告中的 `src/app.py` 可以匹配。两个选项分别接受 `native`、`windows`、`posix`，省略时按运行评审的系统解释。直接扫描目录时只需指定基线的风格。报告文件本身的路径仍按本机规则读取。

schema 2 没有记录扫描平台。POSIX 文件名中的反斜杠是普通字符，只有 Windows 风格才将它作为分隔符。选择跨平台比较后，报告中的目录分隔符统一显示为 `/`，大小写保持不变。若同一份报告里的两条不同文件路径因此发生冲突，评审会返回 2。请使用同一项目根目录下的相对路径，工具不会推断盘符、挂载点或目录前缀的对应关系。

## 核对可能改名的函数

两侧都有源码时，可用 `--suggest-renames` 单独查看中高风险函数的改名线索。

```sh
python3 quality_agent/review.py ../shop-current --baseline-dir ../shop-before --suggest-renames
```

候选显示在标准错误流中。每行给出两处行号，末尾的 JSON 数组列出逐个参数。例如，核对 `app.py` 中的 `cost` 和 `price` 确实是同一个函数后，可以重新运行并追加 `--move-function app.py cost app.py price`。数组不是 shell 命令。候选不会改变评审清单或退出状态，也不受 `--top` 的展示限制。

助手先在同一文件中查找消失和新增的模块级函数或同一类的直接方法。若文件也已改名，先用 `--rename` 指明对应关系。两端都要能用行号定位到唯一的声明，忽略声明名和位置后的 Python 语法树必须在各自作用域内唯一且相同。会跳过已指定的映射、带装饰器的函数、条件定义、重名或赋值冲突及不能读取或解析的文件。对方法还会核对类名、基类和类装饰器。源码仅解析，不导入执行。

### 继续核对改名函数内部的局部函数

如果 `cost` 改名成 `price`，内部的 `fee` 仍叫原名，其限定名也会从 `cost.fee` 变成 `price.fee`。核对父函数后，把已确认的映射和 `--suggest-renames` 一起传入。

```sh
python3 quality_agent/review.py ../shop-current --baseline-dir ../shop-before \
  --move-function app.py cost app.py price --suggest-renames
```

父函数也可以跨文件移动。只有父函数除名称和位置外的语法树一致，且同名的直接局部函数在两边都唯一时，才会给出下一条线索。不会递归猜测更深层的函数。核对后再追加 `--move-function app.py cost.fee app.py price.fee`。只确认父函数不会把局部函数从评审中移除。

语法树相同仍可能受外部状态、调用方和绑定变化影响。请检查代码和测试后再决定是否配对。扫描期间不要修改两个检出目录。没有线索也可能是函数改名时同时改了签名或实现。

### 复用已核对的函数映射

一次重构涉及多个函数时，可以把逐条核对过的参数数组保存为 `moves.json`，在复查和 CI 中复用。只复制认可的数组，保留最外层方括号。原始提示日志不能直接作为输入。

```json
[
  ["--move-function", "app.py", "cost", "app.py", "price"],
  ["--move-function", "app.py", "cost.fee", "app.py", "price.fee"]
]
```

```sh
python3 quality_agent/review.py ../shop-current --baseline-dir ../shop-before \
  --moves-file moves.json --suggest-renames
python3 quality_agent/review.py --report after.json --baseline before.json --moves-file moves.json
```

每个文件须为 UTF-8 编码的非空 JSON 数组，最多 1 MiB。每项只能包含 `--move-function` 和四个非空字符串。可重复传文件，也可和命令行映射混用。所有映射按同一套规则一起检查，格式错误、端点重复或缺失均返回 2，不生成部分评审。映射后复杂度上升仍会报告。更换比较版本时请重新核对函数身份，路径与名称仍然匹配并不能保证实现未被替换。

### 逐项检查实际匹配的定义

评审清单会略过没有变差的函数。要核对每一对显式映射实际匹配了哪两处定义，可加 `--explain-moves`，将标准错误单独保存。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --moves-file moves.json --explain-moves 2> checked.json
```

成功完成比较后，标准错误的第一行是包含 `reviewed_moves` 数组的 JSON 对象。每项的 `before` 和 `after` 分别列出两边报告的文件路径、限定名、起始行、风险等级、圈复杂度、认知复杂度和嵌套深度。路径按两侧报告的路径风格规范化。即使文件同时改名，也会保留原文件位置。

数组按 `--move-function` 和 `--moves-file` 的传入顺序列出所有显式函数映射，包括低风险、指标未变以及被 `--top` 隐藏的项。不会列出隐式匹配的分派处理函数。标准输出和退出状态保持不变。若同时使用 `--suggest-renames`，第一行之后是仍待确认的提示文本，此时不要把整段标准错误当作一个 JSON 文件。映射无效时只输出诊断。

## 跟踪函数改名和拆分文件

将部分函数移出文件后，可用 `--move-function` 指出旧文件、旧限定名、新文件和新限定名。以下示例中，`service.py` 保留了其他函数。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --move-function service.py _load storage.py load \
  --move-function service.py OldReader.read reader.py Reader.read
```

同文件改名时，两边填写同一路径。先对照源码确认函数身份，工具不会推断实现是否等价。指标没有上升的已映射函数不再列为新增。指标上升时会保留原位置和改名前的限定名。

使用报告原始路径和完整限定名，路径风格与各自报告一致。同时使用 `--rename` 时，工具会先应用整文件映射，再检查函数位置冲突。交换名称或连续改名要一次给齐映射。若任一端缺失、有多条同名定义，或与未映射函数冲突，比较会报错。未显式映射的函数沿用原有匹配规则。

局部函数需单独映射。若外层函数改名后原名被复用，且两边都存在同名局部函数，工具会拒绝按原名直接配对。

若扫描器和报告读取器都支持 [单分派](https://docs.python.org/3/library/functools.html#functools.singledispatch) 的 `dispatch_key`，请映射分派入口。例如，入口 `preview` 接替 `current`，原来的 `current` 改名为 `legacy`，可同时指定以下两项。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --move-function price.py current price.py legacy \
  --move-function price.py preview price.py current
```

工具按入口所属的模块或类区分同名实现，只跟踪处理函数名和注册类型都未变的定义及其同名局部函数。新增类型不会继承已删除处理函数的指标。遇到重复注册同名同类型的定义、作用域不明确或处理函数映射冲突时，比较会报错。没有角色标记时仍按原顺序匹配，请人工核对同名处理函数。

## 对齐条件分支中的同名定义

同一个函数可能在不同平台分支中各定义一次。调整分支顺序后，按出现顺序匹配可能把两个平台的实现混在一起。请对照源码，用 `--match-definition` 指明基线文件、完整限定名、基线和当前报告中的 `start_line`。例如，以下两项将旧文件第 5 行的实现与新文件第 42 行的实现配对，并将第 56 行的实现与第 5 行的实现配对。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --rename pricing/rates.py plans/bands.py \
  --match-definition pricing/rates.py Delivery.quote.rate 5 42 \
  --match-definition pricing/rates.py Delivery.quote.rate 56 5
```

没有文件改名时省略 `--rename`。文件路径始终按基线风格填写。行号可以相同，但两端都必须唯一定位到同名、同角色的定义，且至少一侧有多个这样的定义。无法识别对应角色、重复使用同一条记录或与 `--move-function` 冲突时，命令返回 2。工具不验证两段代码的业务含义是否相同。

指定配对后，该组中未配对的当前定义及未单独配对的局部函数按“基线未见”处理。请为需要比较的每一对重复定义分别指定行号。未涉及的函数仍按原规则匹配。

## 文件改名后继续比较

例如，把 `src/old.py` 移到 `src/new.py` 后，只要函数的限定名保持不变，就可以把旧指标带到新路径。使用两份现成报告时运行以下命令。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --rename src/old.py src/new.py
```

也可以用目录替换 `--report after.json`，并为其他文件重复传入 `--rename 旧路径 新路径`。使用报告中的相对路径。在 Git 工作区中可先用 `git diff --name-status --find-renames --diff-filter=R BASE HEAD` 核对文件路径。[Git 的改名检测](https://git-scm.com/docs/git-diff)依据相似度推断，工具只采用显式传入的映射。

改名时旧路径遵循基线风格，新路径遵循当前报告风格。例如在上面的跨平台命令后添加 `--rename 'src\old.py' src/new.py`。若只有分隔符不同，无需添加改名映射。

仅改路径、指标不变的函数会从增量清单消失。若指标上升，清单会同时展示原位置、新位置和变化值。每条路径在对应报告中都必须有函数记录，映射必须一一对应。交换路径时需同时提供两个方向。遇到目标冲突或缺少文件记录时，工具会拒绝比较并指出问题。函数改名或同名定义顺序改变仍需人工确认。

## 让 CI 按增量风险决定是否通过

以下命令把评审结果写入 JSON 文件。若本次出现基线未见的高风险函数，或现有函数任一指标上升且当前为高风险，命令会返回 1。原本就存在且没有变差的高风险函数不会阻止通过。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --fail-on high --json --top 10 > review.json
```

| 参数 | 检查范围 |
|---|---|
| `--fail-on medium` | 中风险和高风险建议 |
| `--fail-on high` | 只计高风险建议 |
| 不传 `--fail-on` | 仅评审，发现问题仍返回 0 |

检查通过返回 0，达到指定风险阈值返回 1，命令行参数、报告或扫描错误返回 2。出错时请查看标准错误输出。省略 `--baseline` 会检查整个当前报告，重命名的文件可配合 `--rename` 对齐。请确保两份输入均未过滤、扫描范围及配置一致。

`--top` 只限制展示条数。阈值始终检查完整的建议列表。可独立使用 `--json`。评审格式版本为 `review_version: 1`。读取 `total_findings` 获取完整建议数，`gate.matched` 获取触发阈值的总数，`gate.passed` 表示是否通过。未设置阈值时 `gate` 为 `null`。每条 `findings` 含 `current`、可选的 `baseline`、重构建议和变化类型。变化类型 `current` 表示未指定基线，`unmatched` 表示未找到对应记录，`increased` 表示至少一项指标上升。指标 `cc`、`cognitive`、`depth` 分别代表圈复杂度、认知复杂度和嵌套深度。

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
