# 对照基准

`cases/` 是输入，`golden/` 是安卓版所用的原版 Java 库给出的答案，由 `java/Oracle.java` 生成：
jsoup 1.16.2、JsoupXpath 2.5.3、json-path 2.10.0。Go 测试只读这两个目录，不需要 Java，也不联网。

重新生成（把上述 jar 及其依赖放进同一个目录 `$LIB`）：

```
cd java && java -cp "$LIB/*" Oracle.java [css|xpath|jsonpath]
```
