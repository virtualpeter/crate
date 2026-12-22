package koly

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type plistNode struct {
	kind string
	text string
	kids []*plistNode
	keys []string
	dict map[string]*plistNode
}

func parseXMLPlist(data []byte) (*plistNode, error) {
	d := xml.NewDecoder(strings.NewReader(string(data)))
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "plist" {
			n, err := readPlistValue(d)
			if err != nil {
				return nil, err
			}
			return n, nil
		}
	}
}

func readPlistValue(d *xml.Decoder) (*plistNode, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return readPlistElement(d, t)
		case xml.EndElement:
			return nil, fmt.Errorf("plist: unexpected end")
		}
	}
}

func readPlistElement(d *xml.Decoder, se xml.StartElement) (*plistNode, error) {
	switch se.Name.Local {
	case "dict":
		n := &plistNode{kind: "dict", dict: map[string]*plistNode{}}
		var key string
		haveKey := false
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var s string
					if err := d.DecodeElement(&s, &t); err != nil {
						return nil, err
					}
					key, haveKey = s, true
					continue
				}
				if !haveKey {
					return nil, fmt.Errorf("plist: dict value without key")
				}
				v, err := readPlistElement(d, t)
				if err != nil {
					return nil, err
				}
				n.dict[key] = v
				n.keys = append(n.keys, key)
				haveKey = false
			case xml.EndElement:
				if t.Name.Local == "dict" {
					return n, nil
				}
			}
		}
	case "array":
		n := &plistNode{kind: "array"}
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := readPlistElement(d, t)
				if err != nil {
					return nil, err
				}
				n.kids = append(n.kids, v)
			case xml.EndElement:
				if t.Name.Local == "array" {
					return n, nil
				}
			}
		}
	case "data":
		var s string
		if err := d.DecodeElement(&s, &se); err != nil {
			return nil, err
		}
		raw, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == '\t' || r == ' ' {
				return -1
			}
			return r
		}, s))
		if err != nil {
			return nil, err
		}
		return &plistNode{kind: "data", text: string(raw)}, nil
	case "string", "integer", "true", "false":
		var s string
		if se.Name.Local == "true" || se.Name.Local == "false" {
			if err := d.Skip(); err != nil && err != io.EOF {
				return nil, err
			}
			return &plistNode{kind: se.Name.Local, text: se.Name.Local}, nil
		}
		if err := d.DecodeElement(&s, &se); err != nil {
			return nil, err
		}
		return &plistNode{kind: se.Name.Local, text: s}, nil
	default:
		if err := d.Skip(); err != nil {
			return nil, err
		}
		return &plistNode{kind: se.Name.Local}, nil
	}
}
