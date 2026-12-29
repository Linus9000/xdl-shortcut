// Generates XDL.unsigned.shortcut. Sign it on a Mac with ./sign.sh.
//
// Usage: go run build.go
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"unicode/utf16"
)

const (
	name      = "XDL"
	api       = "https://api.fxtwitter.com/status/"
	idPattern = `(?<=/status/)\d+`
)

type (
	dict = map[string]any
	list = []any
)

var actions list

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// add appends an action and returns a reference to its output.
func add(kind string, params dict) dict {
	uid := newID()
	p := dict{"UUID": uid}
	maps.Copy(p, params)
	actions = append(actions, dict{
		"WFWorkflowActionIdentifier": "is.workflow.actions." + kind,
		"WFWorkflowActionParameters": p,
	})
	return dict{"Type": "ActionOutput", "OutputUUID": uid, "OutputName": kind}
}

func variable(name string) dict {
	return dict{"Type": "Variable", "VariableName": name}
}

func ref(value dict) dict {
	return dict{"Value": value, "WFSerializationType": "WFTextTokenAttachment"}
}

// text builds a string mixing literals (string) and references (dict).
func text(parts ...any) dict {
	str, attachments := "", dict{}
	for _, part := range parts {
		switch part := part.(type) {
		case string:
			str += part
		case dict:
			pos := len(utf16.Encode([]rune(str)))
			attachments[fmt.Sprintf("{%d, 1}", pos)] = part
			str += "\ufffc"
		default:
			log.Panicf("text: unsupported part %T", part)
		}
	}
	return dict{
		"Value":               dict{"string": str, "attachmentsByRange": attachments},
		"WFSerializationType": "WFTextTokenString",
	}
}

// block emits a control flow action's start and end around the given bodies,
// with an "otherwise" marker between them.
func block(kind string, params dict, bodies ...func()) {
	group := newID()
	mark := func(mode int, params dict) {
		p := dict{"GroupingIdentifier": group, "WFControlFlowMode": mode}
		maps.Copy(p, params)
		add(kind, p)
	}
	mark(0, params)
	for i, body := range bodies {
		if i > 0 {
			mark(1, nil)
		}
		body()
	}
	mark(2, nil)
}

func ifHasValue(value dict, then, otherwise func()) {
	block("conditional", dict{
		"WFCondition": 100,
		"WFInput":     dict{"Type": "Variable", "Variable": ref(value)},
	}, then, otherwise)
}

func forEach(value dict, body func()) {
	block("repeat.each", dict{"WFInput": ref(value)}, body)
}

func getKey(value dict, key string) dict {
	return add("getvalueforkey", dict{
		"WFInput":                  ref(value),
		"WFGetDictionaryValueType": "Value",
		"WFDictionaryKey":          key,
	})
}

func match(value dict, pattern ...any) dict {
	return add("text.match", dict{
		"text":                     text(value),
		"WFMatchTextPattern":       text(pattern...),
		"WFMatchTextCaseSensitive": false,
	})
}

func first(value dict) dict {
	return add("getitemfromlist", dict{"WFInput": ref(value), "WFItemSpecifier": "First Item"})
}

func setVar(name string, value dict) {
	add("setvariable", dict{"WFVariableName": name, "WFInput": ref(value)})
}

func alert(title, message string) {
	add("alert", dict{
		"WFAlertActionTitle":             title,
		"WFAlertActionMessage":           message,
		"WFAlertActionCancelButtonShown": false,
	})
}

func save(url dict) {
	video := add("downloadurl", dict{"WFURL": text(url)})
	add("savetocameraroll", dict{"WFInput": ref(video)})
}

// --- The shortcut itself ---------------------------------------------------

func buildActions() {
	link := add("gettext", dict{"WFTextActionText": text(dict{"Type": "ExtensionInput"})})
	postID := first(match(link, idPattern))

	ifHasValue(postID, func() {
		response := add("downloadurl", dict{"WFURL": text(api, postID)})
		post := add("detect.dictionary", dict{"WFInput": ref(response)})

		// Use the post's own videos, or else those of the post it quotes.
		own := getKey(post, "tweet.media.videos")
		ifHasValue(own, func() {
			setVar("Videos", own)
		}, func() {
			setVar("Videos", getKey(post, "tweet.quote.media.videos"))
		})

		ifHasValue(variable("Videos"), func() {
			// The API's "url" is already the highest-bitrate MP4 (GIFs included).
			forEach(variable("Videos"), func() {
				save(getKey(variable("Repeat Item"), "url"))
			})
			// Signal success without leaving anything in Notification Center.
			add("vibrate", nil)
		}, func() {
			alert("No video found", "The post has no video, or it is private, "+
				"deleted or age-restricted.")
		})
	}, func() {
		alert("Not a post link", "Share a post from X, or copy its link first.")
	})
}

// --- Write it out ----------------------------------------------------------

func main() {
	log.SetFlags(0)
	buildActions()

	workflow := dict{
		"WFWorkflowName":                       name,
		"WFWorkflowActions":                    actions,
		"WFWorkflowClientVersion":              "2605.0.5",
		"WFWorkflowMinimumClientVersion":       900,
		"WFWorkflowMinimumClientVersionString": "900",
		"WFWorkflowIcon": dict{
			"WFWorkflowIconStartColor":  463140863,
			"WFWorkflowIconGlyphNumber": 59511,
		},
		"WFWorkflowTypes":                     list{"ActionExtension"},
		"WFWorkflowInputContentItemClasses":   list{"WFURLContentItem", "WFStringContentItem"},
		"WFWorkflowOutputContentItemClasses":  list{},
		"WFWorkflowImportQuestions":           list{},
		"WFWorkflowHasShortcutInputVariables": true,
		"WFWorkflowHasOutputFallback":         false,
		"WFWorkflowNoInputBehavior": dict{
			"Name":       "WFWorkflowNoInputBehaviorGetClipboard",
			"Parameters": dict{},
		},
	}

	// Write next to this source file, wherever it is run from.
	_, src, _, _ := runtime.Caller(0)
	out := filepath.Join(filepath.Dir(src), name+".unsigned.shortcut")
	if err := os.WriteFile(out, encodePlist(workflow), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Wrote %s (%d actions)\n", filepath.Base(out), len(actions))
}

// --- Binary property list encoder ------------------------------------------

type plist struct {
	objects []any
	refs    map[any]int // scalar value or dict pointer -> object number
	kids    map[int][]int
}

// encodePlist supports the types used above: dict, list, string, bool and
// non-negative int.
func encodePlist(root any) []byte {
	p := plist{refs: map[any]int{}, kids: map[int][]int{}}
	p.flatten(root)

	refSize := uintSize(uint64(len(p.objects)))
	var buf bytes.Buffer
	buf.WriteString("bplist00")
	offsets := make([]int, len(p.objects))
	for i, obj := range p.objects {
		offsets[i] = buf.Len()
		switch v := obj.(type) {
		case bool:
			if v {
				buf.WriteByte(0x09)
			} else {
				buf.WriteByte(0x08)
			}
		case int:
			writeInt(&buf, v)
		case string:
			if units := utf16.Encode([]rune(v)); len(units) == len(v) { // ASCII
				writeHead(&buf, 0x50, len(v))
				buf.WriteString(v)
			} else {
				writeHead(&buf, 0x60, len(units))
				binary.Write(&buf, binary.BigEndian, units)
			}
		case list:
			writeHead(&buf, 0xA0, len(v))
		case dict:
			writeHead(&buf, 0xD0, len(v))
		}
		for _, kid := range p.kids[i] {
			writeUint(&buf, uint64(kid), refSize)
		}
	}

	tableOffset := buf.Len()
	offsetSize := uintSize(uint64(tableOffset))
	for _, offset := range offsets {
		writeUint(&buf, uint64(offset), offsetSize)
	}
	buf.Write([]byte{0, 0, 0, 0, 0, 0, byte(offsetSize), byte(refSize)})
	writeUint(&buf, uint64(len(p.objects)), 8)
	writeUint(&buf, 0, 8) // root object
	writeUint(&buf, uint64(tableOffset), 8)
	return buf.Bytes()
}

// flatten numbers value and everything below it, reusing equal scalars and
// shared dicts.
func (p *plist) flatten(value any) int {
	var key any
	switch v := value.(type) {
	case string, bool, int:
		key = v
	case dict:
		key = reflect.ValueOf(v).Pointer()
	case list:
	default:
		log.Panicf("plist: unsupported type %T", value)
	}
	if n, ok := p.refs[key]; ok {
		return n
	}
	n := len(p.objects)
	p.objects = append(p.objects, value)
	if key != nil {
		p.refs[key] = n
	}

	var kids []int
	switch v := value.(type) {
	case list:
		for _, item := range v {
			kids = append(kids, p.flatten(item))
		}
	case dict:
		keys := slices.Sorted(maps.Keys(v))
		for _, k := range keys {
			kids = append(kids, p.flatten(k))
		}
		for _, k := range keys {
			kids = append(kids, p.flatten(v[k]))
		}
	}
	p.kids[n] = kids
	return n
}

// uintSize returns how many bytes (1, 2, 4 or 8) are needed to store n.
func uintSize(n uint64) int {
	switch {
	case n < 1<<8:
		return 1
	case n < 1<<16:
		return 2
	case n < 1<<32:
		return 4
	}
	return 8
}

func writeUint(buf *bytes.Buffer, n uint64, size int) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	buf.Write(b[8-size:])
}

func writeInt(buf *bytes.Buffer, n int) {
	if n < 0 {
		log.Panicf("plist: negative int %d", n)
	}
	size := uintSize(uint64(n))
	buf.WriteByte(map[int]byte{1: 0x10, 2: 0x11, 4: 0x12, 8: 0x13}[size])
	writeUint(buf, uint64(n), size)
}

// writeHead writes an object's type marker and length.
func writeHead(buf *bytes.Buffer, marker byte, n int) {
	if n < 15 {
		buf.WriteByte(marker | byte(n))
		return
	}
	buf.WriteByte(marker | 0x0F)
	writeInt(buf, n)
}
