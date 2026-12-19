// Runs the Java libraries the Android app uses over the cases in ../cases and
// writes what they answer to ../golden. See ../README.md.
import com.google.gson.*;
import java.io.*;
import java.nio.file.*;
import java.util.*;
import org.jsoup.Jsoup;
import org.jsoup.nodes.*;
import org.jsoup.parser.Parser;
import org.jsoup.select.Elements;
import org.seimicrawler.xpath.*;
import com.jayway.jsonpath.*;

public class Oracle {
    static String s(JsonObject o, String k) { return o.has(k) ? o.get(k).getAsString() : null; }

    static Document parse(JsonObject c) {
        String h = s(c, "doc");
        return c.has("xml") ? Jsoup.parse(h, Parser.xmlParser()) : Jsoup.parse(h);
    }

    static JsonElement str(Object v) { return v == null ? JsonNull.INSTANCE : new JsonPrimitive(String.valueOf(v)); }

    static JsonElement css(Document d, String q) {
        JsonArray a = new JsonArray();
        for (Element e : d.select(q)) {
            JsonArray r = new JsonArray();
            r.add(e.outerHtml()); r.add(e.text()); r.add(e.ownText()); r.add(e.data());
            StringBuilder b = new StringBuilder();
            for (TextNode t : e.textNodes()) b.append('[').append(t.text()).append(']');
            r.add(b.toString());
            a.add(r);
        }
        return a;
    }

    static JsonElement xpath(Document d, String q) {
        JsonArray a = new JsonArray();
        List<JXNode> l = JXDocument.create(d.children()).selN(q);
        for (JXNode n : l) {
            JsonArray r = new JsonArray();
            r.add(n.isElement() ? "el" : "val"); r.add(str(n.toString())); r.add(str(n.asString()));
            a.add(r);
        }
        return a;
    }

    static JsonElement json(String doc, String q) {
        Object v = JsonPath.parse(doc).read(q);
        JsonObject o = new JsonObject();
        o.addProperty("str", String.valueOf(v));
        o.addProperty("type", v == null ? "null" : v instanceof List ? "list" : v instanceof Map ? "map" : v.getClass().getSimpleName());
        if (v instanceof List) {
            JsonArray a = new JsonArray();
            for (Object x : (List<?>) v) a.add(String.valueOf(x));
            o.add("items", a);
        }
        return o;
    }

    interface Q { JsonElement run(JsonObject c, String q) throws Exception; }

    static void run(String name, Q f) throws Exception {
        JsonArray in = JsonParser.parseString(Files.readString(Path.of("../cases", name + ".json"))).getAsJsonArray();
        JsonArray out = new JsonArray();
        for (JsonElement e : in) {
            JsonObject c = e.getAsJsonObject();
            JsonArray rs = new JsonArray();
            for (JsonElement q : c.getAsJsonArray("queries")) {
                try { rs.add(f.run(c, q.getAsString())); }
                catch (Throwable t) { JsonObject x = new JsonObject(); x.addProperty("error", String.valueOf(t.getClass().getSimpleName())); rs.add(x); }
            }
            out.add(rs);
        }
        Files.createDirectories(Path.of("../golden"));
        Files.writeString(Path.of("../golden", name + ".json"), new GsonBuilder().disableHtmlEscaping().serializeNulls().setPrettyPrinting().create().toJson(out) + "\n");
        System.out.println(name + ": " + in.size() + " documents");
    }

    public static void main(String[] a) throws Exception {
        Set<String> only = new HashSet<>(Arrays.asList(a));
        if (only.isEmpty() || only.contains("css")) run("css", (c, q) -> css(parse(c), q));
        if (only.isEmpty() || only.contains("xpath")) run("xpath", (c, q) -> xpath(parse(c), q));
        if (only.isEmpty() || only.contains("jsonpath")) run("jsonpath", (c, q) -> json(s(c, "doc"), q));
    }
}
