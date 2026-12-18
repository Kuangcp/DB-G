package plan

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type showPlanNode struct {
	name     string
	attrs    map[string]string
	children []*showPlanNode
}

func parseShowPlanXML(raw string) (*showPlanNode, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("SQL Server 计划为空")
	}
	dec := xml.NewDecoder(strings.NewReader(raw))
	var root *showPlanNode
	var stack []*showPlanNode
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("SQL Server 计划不是合法 XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &showPlanNode{name: t.Name.Local, attrs: make(map[string]string, len(t.Attr))}
			for _, a := range t.Attr {
				n.attrs[a.Name.Local] = a.Value
			}
			if root == nil {
				root = n
			}
			if len(stack) > 0 {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, errors.New("SQL Server 计划 XML 为空")
	}
	return root, nil
}

func findFirstShowPlanRelOp(n *showPlanNode) *showPlanNode {
	if n == nil {
		return nil
	}
	if n.name == "RelOp" {
		return n
	}
	for _, c := range n.children {
		if got := findFirstShowPlanRelOp(c); got != nil {
			return got
		}
	}
	return nil
}

func parseSQLServerPlan(raw any) ([]PlanNode, error) {
	xmlText := text(raw)
	root, err := parseShowPlanXML(xmlText)
	if err != nil {
		return nil, err
	}
	rel := findFirstShowPlanRelOp(root)
	if rel == nil {
		return nil, errors.New("SQL Server 计划缺少 RelOp")
	}
	return []PlanNode{showPlanRelOp(rel)}, nil
}

func showPlanRelOp(el *showPlanNode) PlanNode {
	physical := el.attrs["PhysicalOp"]
	logical := el.attrs["LogicalOp"]
	op := physical
	if op == "" {
		op = logical
	}
	if op == "" {
		op = "RelOp"
	}
	n := PlanNode{
		Op:     op,
		Cost:   planFloat(el.attrs["TotalSubtreeCost"]),
		Rows:   planFloat(el.attrs["EstimateRows"]),
		Detail: "",
	}
	var details []string
	if logical != "" && logical != physical {
		details = append(details, "Logical: "+logical)
	}
	if strings.EqualFold(el.attrs["Parallel"], "true") {
		details = append(details, "Parallel")
	}
	var actualElapsedMax float64
	scanShowPlanMeta(el, func(e *showPlanNode) {
		switch e.name {
		case "Object":
			if table := cleanShowPlanIdent(e.attrs["Table"]); table != "" {
				if n.Relation == "" {
					n.Relation = table
				}
			}
			if idx := cleanShowPlanIdent(e.attrs["Index"]); idx != "" {
				details = append(details, "Index: "+idx)
			}
		case "RunTimeCountersPerThread":
			n.ActualRows += planFloatAttr(e.attrs["ActualRows"])
			n.Loops += planFloatAttr(e.attrs["ActualExecutions"])
			if ms := planFloatAttr(e.attrs["ActualElapsedms"]); ms > actualElapsedMax {
				actualElapsedMax = ms
			}
		}
	})
	if actualElapsedMax > 0 {
		n.Actual = time.Duration(actualElapsedMax * float64(time.Millisecond))
	}
	n.Detail = strings.Join(details, "; ")
	var children []*showPlanNode
	collectShowPlanChildRelOps(el, &children)
	for _, c := range children {
		n.Children = append(n.Children, showPlanRelOp(c))
	}
	return n
}

func scanShowPlanMeta(el *showPlanNode, fn func(*showPlanNode)) {
	for _, c := range el.children {
		if c.name == "RelOp" {
			continue
		}
		fn(c)
		scanShowPlanMeta(c, fn)
	}
}

func collectShowPlanChildRelOps(el *showPlanNode, out *[]*showPlanNode) {
	for _, c := range el.children {
		if c.name == "RelOp" {
			*out = append(*out, c)
			continue
		}
		collectShowPlanChildRelOps(c, out)
	}
}

func cleanShowPlanIdent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	return s
}

func planFloatAttr(s string) float64 { return planFloat(s) }

func planFloat(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if i := strings.IndexAny(s, " ("); i >= 0 {
		s = s[:i]
	}
	v, _ := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	return v
}
