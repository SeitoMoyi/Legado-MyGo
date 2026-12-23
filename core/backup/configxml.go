package backup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// xmlEntry represents one child element inside an Android SharedPreferences <map>.
type xmlEntry struct {
	Tag   string // string, int, long, float, boolean, set
	Name  string
	Value string   // attribute value for int/long/float/boolean; text body for string
	Items []string // for <set><string>...</string></set>
}

// configMap holds parsed SharedPreferences entries in insertion order.
type configMap struct {
	order   []string
	entries map[string]xmlEntry
}

func newConfigMap() *configMap {
	return &configMap{entries: make(map[string]xmlEntry)}
}

func (m *configMap) set(e xmlEntry) {
	if _, ok := m.entries[e.Name]; !ok {
		m.order = append(m.order, e.Name)
	}
	m.entries[e.Name] = e
}

func (m *configMap) get(name string) (xmlEntry, bool) {
	e, ok := m.entries[name]
	return e, ok
}

func (m *configMap) delete(name string) {
	if _, ok := m.entries[name]; !ok {
		return
	}
	delete(m.entries, name)
	for i, k := range m.order {
		if k == name {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}

func (m *configMap) getString(name string) (string, bool) {
	e, ok := m.entries[name]
	if !ok {
		return "", false
	}
	return e.Value, true
}

func (m *configMap) getInt(name string) (int, bool) {
	e, ok := m.entries[name]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(e.Value))
	if err != nil {
		return 0, false
	}
	return n, true
}

func (m *configMap) getBool(name string) (bool, bool) {
	e, ok := m.entries[name]
	if !ok {
		return false, false
	}
	b, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(e.Value)))
	if err != nil {
		return false, false
	}
	return b, true
}

func (m *configMap) setString(name, val string) {
	m.set(xmlEntry{Tag: "string", Name: name, Value: val})
}

func (m *configMap) setInt(name string, val int) {
	m.set(xmlEntry{Tag: "int", Name: name, Value: strconv.Itoa(val)})
}

func (m *configMap) setBool(name string, val bool) {
	m.set(xmlEntry{Tag: "boolean", Name: name, Value: strconv.FormatBool(val)})
}

func parseConfigXML(data []byte) (*configMap, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return newConfigMap(), nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	cm := newConfigMap()
	inMap := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &EntryParseError{Entry: "config.xml", Err: err}
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !inMap {
			if se.Name.Local != "map" {
				return nil, fmt.Errorf("config.xml 根节点不是 <map>")
			}
			inMap = true
			continue
		}
		name := xmlAttr(se.Attr, "name")
		if name == "" {
			if err := dec.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		switch se.Name.Local {
		case "string":
			var body string
			if err := dec.DecodeElement(&body, &se); err != nil {
				return nil, err
			}
			cm.set(xmlEntry{Tag: "string", Name: name, Value: body})
		case "int", "long", "float", "boolean":
			val := xmlAttr(se.Attr, "value")
			if err := dec.Skip(); err != nil {
				return nil, err
			}
			cm.set(xmlEntry{Tag: se.Name.Local, Name: name, Value: val})
		case "set":
			var setEl struct {
				Strings []string `xml:"string"`
			}
			if err := dec.DecodeElement(&setEl, &se); err != nil {
				return nil, err
			}
			cm.set(xmlEntry{Tag: "set", Name: name, Items: setEl.Strings})
		default:
			if err := dec.Skip(); err != nil {
				return nil, err
			}
		}
	}
	if !inMap {
		return nil, fmt.Errorf("config.xml 缺少 <map> 节点")
	}
	return cm, nil
}

func xmlAttr(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func marshalConfigXML(cm *configMap) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("<?xml version='1.0' encoding='utf-8' standalone='yes' ?>\n<map>\n")
	keys := make([]string, 0, len(cm.order))
	seen := make(map[string]bool, len(cm.order))
	for _, k := range cm.order {
		if _, ok := cm.entries[k]; ok && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var extra []string
	for k := range cm.entries {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)

	for _, k := range keys {
		e := cm.entries[k]
		switch e.Tag {
		case "string":
			buf.WriteString("    <string name=\"")
			_ = xml.EscapeText(&buf, []byte(e.Name))
			buf.WriteString("\">")
			_ = xml.EscapeText(&buf, []byte(e.Value))
			buf.WriteString("</string>\n")
		case "int", "long", "float", "boolean":
			buf.WriteString("    <")
			buf.WriteString(e.Tag)
			buf.WriteString(" name=\"")
			_ = xml.EscapeText(&buf, []byte(e.Name))
			buf.WriteString("\" value=\"")
			_ = xml.EscapeText(&buf, []byte(e.Value))
			buf.WriteString("\" />\n")
		case "set":
			buf.WriteString("    <set name=\"")
			_ = xml.EscapeText(&buf, []byte(e.Name))
			buf.WriteString("\">\n")
			for _, item := range e.Items {
				buf.WriteString("        <string>")
				_ = xml.EscapeText(&buf, []byte(item))
				buf.WriteString("</string>\n")
			}
			buf.WriteString("    </set>\n")
		}
	}
	buf.WriteString("</map>\n")
	return buf.Bytes(), nil
}
