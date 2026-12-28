# 雷达与发射后导引头状态

[English](ACMI_SENSOR_STATES.md) · [导出指南](acmi-export.zh-CN.md)

`-missile-seeker` 和 `-radar-modes` 默认开启，与导出载机目标指定的
`-radar-locks` 独立。分别使用 `-missile-seeker=false`、`-radar-modes=false`
关闭。默认仍为 ACMI 2.1，读取原生字段和标签不需要额外插件。

## 原生字段与显示

| 信息 | 原生 ACMI 表达 | 限制 |
| --- | --- | --- |
| 雷达开关和指向 | `RadarMode=0/1`、`RadarAzimuth`、`RadarElevation` | 未知状态用 0 清除显示，另以 `WT_RadarMode=unknown` 区分已确认关闭。 |
| 游戏中的具体模式 | `Label`，例如 `TWS MED` | 显示名独立映射，`WT_RadarPattern` 保留原始 ID；不虚构 TWS、STT、PD 的 Tacview 数字枚举。 |
| 雷达导引头跟踪 | `LockedTargetMode=1` 及有效的 `LockedTargetRange` | 距离是导引头报告的估计值，不是几何真值。 |
| 导弹目标引用 | `LockedTarget`、`WT_SeekerTargetSource=TrackEstimate` | 仅 609 位雷达 `TRK` 的目标估计可产生；目标由匹配推断，不是直接读出的 UID。 |
| 明确 ARH 的搜索／跟踪 | 导弹的 `RadarMode=1` | 只有雷达导引头块不足以证明主动雷达制导。 |
| 导引头详细状态 | 原生 `Label`：`SRC`（搜索）、`TRK`（跟踪）、`N/A`（未知／不可用），追加在原有 INS 标签之后 | IR 块没有已确认的锁定位，计时为 0 不作为锁定证据。 |
| 已确认导弹型号 | 原生 `Name` 等既有命名字段 | 歧义型号保持未确认。 |

已用 Tacview 1.9.4.200 实际批量导入并保存 ACMI 2.1，核对了原生字段及
`WT_*` 来源字段的保留。Tacview 会把数字字段的空赋值规范为 0，因此区分
“未知”和“已关闭／无锁定”需要同时查看来源字段。这验证了文件读取和保存，
不等于所有图形面板已验收。尝试运行本机 1.9.5 的批处理时未生成保存文件，
因此不声称已完成该版本的实际导入验证。

## 数据依据与解释

解析器保留有长度限制的原始导引头块，支持 607 位和 609 位雷达搜索／跟踪、
639 位和 641 位雷达过渡，以及 283 位 IR 布局。回放版本 `0x00018C2D` 的
609 位布局仍在第 8–10 位记录模式，目标估计、视线与距离的起点移到
第 12、342、456 位。641 位过渡布局的这三个字段再后移 32 位，可输出
几何数据，锁定状态保留为未知。未知长度保留原始位数据。仅输出有限坐标和通过单位
向量合理性检查的视线数据。导弹 `LockedTarget` 按下文的受限目标估计匹配处理；
不把导弹航迹方向冒充机体姿态来输出相对角。

导弹 `LockedTarget` 随默认的 `-missile-seeker` 导出开启。仅当 WeaponSync 609 位雷达
导引头块为 `TRK` 且具有目标估计时，才使用该块的目标估计点匹配有效的飞机出击，
并排除发射载机。候选位置按最多跨越 1500 ms 的线性插值计算；最近候选误差不超过
150 米，且次近候选与最近候选相差超过 200 米才视为有效匹配。连续两次间隔不超过 1 秒
匹配到同一目标后，才写入 `LockedTarget`。同一目标匹配一旦中断，包括失锁、歧义或
超时，即清除该引用（`LockedTarget=0`，并清空 `WT_SeekerTargetSource`）；目标出击
结束也会使其到期清除。
`WT_SeekerTargetSource=TrackEstimate` 标明目标由目标估计匹配推断，并非从 WeaponSync
直接读出目标 UID。既有 `RadarMode`、`LockedTargetMode` 和原始 `LockedTargetRange`
的处理保持不变。

回放版本 `0x00018C37` 还包含光学和短雷达布局。解析时检查类别、长度和视线单位向量。
两种 575 位布局的视线起点不同，607 位布局也可能属于光学或雷达导引头。
光学空空弹标为 IR。光学空地弹仅凭布局无法区分电视与成像红外，保留 `Optical`。
这些光学和短雷达布局尚无可靠的锁定位，状态仍显示 `N/A`。

固定版本传感器表覆盖 1,373 个型号名称／别名和 317 个传感器定义，
保留 RWR 的槽位占用及资产中收发机、扫描模式、信号的原始顺序，
排除了 6 个有歧义的型号别名。IR、光学和被动
收发机不会标为主动雷达；存在多个雷达时按确定规则选择一个可解析雷达。
未知状态、槽位切换和缺失记录会清除旧值。不编造扫描量程；波束宽度需有明确
数据才输出，目前内嵌表不提供原生波束宽度。

保留既有运行时位布局。跟踪样本证明天线角应取 `Unk4`／`Unk5`，方位向右
为正、俯仰向上为正。在 `#2026.09.17 13.50.59.wrpl` 的 87 组 F-2A ADTW
样本中，与独立计算的目标几何角中位差约为 0.063° 和 0.048°。这是样本验证，
不是对全部格式版本的保证。

## 型号关联扩展

使用精确父实体的弹药快照，并用一致的导引头类别缩小显式型号别名的候选。
只有唯一且高置信度的候选才确定型号；任何未识别的正数量挂载都会阻止
“只识别到一个型号就认为唯一”。混挂歧义、冲突和低置信度别名不赋予型号，
保留已有身份。回放内传播受精确 owner、generation、WeaponID、模板和武器
类别约束，不使用发射顺序、最近对象或跨回放数字 ID 映射。

仍未确定的空射导弹可用 `WT_MissileModelSource=OwnerWeaponRef`，置信度为
`WT_MissileModelConfidence=high`。`WT_WeaponRef` 以十进制记录原始引用，
`WT_WeaponSlot` 记录实际挂点号。导出器从精确的所属实体找到本次出击实际
选择的具名预设或自定义 BLK，按 `WeaponSlot.index` 和预设名解析，仅展开
实际挂载的武器，不采用载机的全部可选挂载。各触发类型列表优先按
`Weapon.order` 排序，缺失时使用 `WeaponSlot.order`；两者均缺失时视为顺序
未验证。武器引用的高 16 位是触发类型（8 表示空对空，7 表示空对地），低
16 位是该触发类型有序列表中的索引；此索引不同于物理挂点编号和 CSV 的
`WeaponID`。直接击杀报告及已有精确型号证据优先。预设、挂点、别名或有效
顺序缺失，索引越界，或证据冲突时保留既有回退，不赋予新型号。地面发射的
导弹和发射器不在此关联范围内。版本化挂载表已内嵌，导出仍为单文件且无需
游戏目录。

若红外空空弹型号仍未知，至少两个不同时刻的布局一致时，才按导航能力
（`direct`、`IOG`、`IOG+DL`）筛选实际挂载或载机的完整可选挂载。
唯一匹配的型号标为 `Inferred`，来源以 `+IRLayout` 结尾。该推断无法证明
数据链正在工作、GNSS 正在使用或导引头已锁定。变体无法区分时保留共同系列名。

## 来源与重建

以后可修改 [`cmd/acmi/data/radar_mode_labels.json`](../cmd/acmi/data/radar_mode_labels.json)
调整雷达显示名，然后重新编译 EXE、重新导出。这份 123 项显示表与传感器配置表
独立；未映射的名称回退到原始 ID。标签不带 `Radar` 前缀和 `(mprf)`／`(hprf)` 收发机后缀，
原始收发机信息保留在 `WT_RadarTransceiver` 中。

- [WT Knowledge Docs 逐帧状态](https://furro404.github.io/WT_KNOWLEDGE_DOCS/03-replays/#24-per-tick-unit-state)
- [Tacview 官方 ACMI 规范](https://raia-software-inc.gitbook.io/tacview/technical-documentation/acmi-telemetry-file-format)
- [固定版本 War-Thunder-Datamine](https://github.com/gszabi99/War-Thunder-Datamine/tree/3acfb7c4b6c7b0ca2b7b62928819c5145e095081)

静态表已内嵌，正常构建和运行不需要网络或 Datamine 目录。主动更新时可在源码仓库根目录运行：

```powershell
python tools/radar-modes/build_radar_modes.py
python -m unittest discover -s tools/radar-modes -p "test_*.py"
```

生成器下载固定版本输入并保留顺序。游戏资产更新可能改变索引含义，仅索引
未越界不代表其他资产版本也兼容。
