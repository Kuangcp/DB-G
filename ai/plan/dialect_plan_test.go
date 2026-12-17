package plan

import (
	"testing"
	"time"
)

func TestParseSQLServerShowPlanXML(t *testing.T) {
	raw := `<ShowPlanXML xmlns="http://schemas.microsoft.com/sqlserver/2004/07/showplan">
<BatchSequence><Batch><Statements><StmtSimple>
<QueryPlan>
<RelOp NodeId="0" PhysicalOp="Sort" LogicalOp="Sort" EstimateRows="10" TotalSubtreeCost="0.8">
  <Sort>
    <RelOp NodeId="1" PhysicalOp="Hash Match" LogicalOp="Inner Join" EstimateRows="10" TotalSubtreeCost="0.5">
      <Hash>
        <RelOp NodeId="2" PhysicalOp="Clustered Index Scan" LogicalOp="Clustered Index Scan" EstimateRows="100" TotalSubtreeCost="0.2">
          <RunTimeInformation><RunTimeCountersPerThread Thread="0" ActualRows="100" ActualExecutions="1" ActualElapsedms="5"/></RunTimeInformation>
          <IndexScan><Object Database="[db]" Schema="[dbo]" Table="[users]" Index="[PK_users]"/></IndexScan>
        </RelOp>
      </Hash>
    </RelOp>
  </Sort>
</RelOp>
</QueryPlan>
</StmtSimple></Statements></Batch></BatchSequence>
</ShowPlanXML>`
	nodes, err := Parse("sqlserver", nil, [][]any{{raw}})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Op != "Sort" || nodes[0].Cost != 0.8 || len(nodes[0].Children) != 1 {
		t.Fatalf("root = %+v", nodes)
	}
	hash := nodes[0].Children[0]
	if hash.Op != "Hash Match" || hash.Detail != "Logical: Inner Join" || len(hash.Children) != 1 {
		t.Fatalf("hash = %+v", hash)
	}
	scan := hash.Children[0]
	if scan.Op != "Clustered Index Scan" || scan.Relation != "users" || scan.ActualRows != 100 ||
		scan.Loops != 1 || scan.Actual != 5*time.Millisecond || scan.Detail != "Index: PK_users" {
		t.Fatalf("scan = %+v", scan)
	}
}

func TestParseOracleDisplayPlan(t *testing.T) {
	lines := []string{
		"Plan hash value: 12345",
		"",
		"---------------------------------------------------------------------",
		"| Id  | Operation           | Name  | E-Rows | Cost (%CPU)| A-Rows | A-Time     |",
		"---------------------------------------------------------------------",
		"|   0 | SELECT STATEMENT    |       |      1 |     4   (0)|      2 | 00:00:00.05 |",
		"|   1 |  NESTED LOOPS       |       |      2 |     4   (0)|      2 | 00:00:00.04 |",
		"|   2 |   TABLE ACCESS FULL | EMP   |     10 |     3   (0)|     10 | 00:00:00.02 |",
		"|   3 |   INDEX UNIQUE SCAN | PK_D  |      1 |     1   (0)|      2 | 00:00:00.01 |",
		"---------------------------------------------------------------------",
	}
	rows := make([][]any, len(lines))
	for i, line := range lines {
		rows[i] = []any{line}
	}
	nodes, err := Parse("oracle", []string{"PLAN_TABLE_OUTPUT"}, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Op != "SELECT STATEMENT" || nodes[0].Cost != 4 || nodes[0].ActualRows != 2 {
		t.Fatalf("root = %+v", nodes)
	}
	if len(nodes[0].Children) != 1 {
		t.Fatalf("children = %+v", nodes[0].Children)
	}
	loop := nodes[0].Children[0]
	if loop.Op != "NESTED LOOPS" || len(loop.Children) != 2 {
		t.Fatalf("loop = %+v", loop)
	}
	scan := loop.Children[0]
	if scan.Op != "TABLE ACCESS FULL" || scan.Relation != "EMP" || scan.Rows != 10 || scan.ActualRows != 10 ||
		scan.Actual != 20*time.Millisecond {
		t.Fatalf("scan = %+v", scan)
	}
	idx := loop.Children[1]
	if idx.Op != "INDEX UNIQUE SCAN" || idx.Relation != "PK_D" {
		t.Fatalf("index = %+v", idx)
	}
}
