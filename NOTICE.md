# NOTICE

本项目以 GPL-3.0 许可证发布（见 [LICENSE](LICENSE)）。

## 参考与致谢

本项目的规则行为、架构设计与测试用例参考了以下 GPL-3.0 开源项目：

1. **CCSSNE/legado**（Legado Android）
   - 仓库：<https://github.com/CCSSNE/legado>
   - 许可证：GNU General Public License v3.0
   - 对照版本：`aa8819f383933923c4355801420e531aa80482f5`（2026-08-11）
   - 角色：行为标准（书源格式、规则解析、网址规则、JS 桥与加密方法语义、数据模型）。

2. **SeitoMoyi/Legado-iOS**
   - 仓库：<https://github.com/SeitoMoyi/Legado-iOS>
   - 许可证：GNU General Public License v3.0
   - 对照版本：`0457d3d61ee2943d6a8e94ef92f12419be8471b6`（2026-11-04）
   - 角色：核心/界面分离架构蓝图与测试用例来源。

3. **Aminark/legado-ios**
   - 仓库：<https://github.com/Aminark/legado-ios>
   - 许可证：GNU General Public License v3.0
   - 对照版本：`72126b61a9f88686b370cfbbd841e81ee91d3a0f`（2026-12-18）
   - 角色：查漏参考。

4. **Android Open Source Project (AOSP) libcore**
   - 许可证：Apache License 2.0
   - 角色：`core/jre/url.go` 参考其 `java.net.URL` 相对路径与点段解析语义。
