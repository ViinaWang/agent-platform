package blackbox

import "testing"

type runtimeReport struct {
	Workload string `json:"workload"`
	Roots int `json:"roots"`
	Tasks int `json:"tasks"`
	Steps int `json:"steps"`
	Ticks int `json:"ticks"`
	Done int `json:"done"`
	Failed int `json:"failed"`
	Canceled int `json:"canceled"`
	FaultRoot int `json:"fault_root,omitempty"`
}

func TestAORRuntimeScenarios(t *testing.T) {
	for _,tc:=range []struct {
		args []string
		exit int
		want runtimeReport
	}{
		{[]string{"-workload=sleep","-tasks=2"},0,runtimeReport{"sleep",2,2,4,3,2,0,0,0}},
		{[]string{"-workload=join","-tasks=2"},0,runtimeReport{"join",2,4,8,3,4,0,0,0}},
		{[]string{"-workload=fault","-tasks=2","-seed=1"},0,runtimeReport{"fault",2,4,8,3,2,2,0,2}},
		{[]string{"-workload=join","-tasks=2","-cancel-after=2"},130,runtimeReport{"join",2,4,2,0,0,0,4,0}},
		{[]string{"-workload=sleep","-tasks=2","-seed=0","-cancel-after=3"},130,runtimeReport{"sleep",2,2,3,2,1,0,1,0}},
		{[]string{"-workload=join","-tasks=1","-capacity=1"},0,runtimeReport{"join",1,1,1,0,0,1,0,0}},
	} {
		check(t,execute(t,"aor",append([]string{"runtime"},tc.args...)...),tc.exit,[]runtimeReport{tc.want})
	}
	for _,args:=range [][]string{{"-capacity=1","-tasks=2"},{"-workload=unknown"},{"-cancel-after=-2"},{"extra"}} {
		got:=execute(t,"aor",append([]string{"runtime"},args...)...)
		if got.code!=2 || len(got.stdout)!=0 || len(got.stderr)==0 { t.Fatal(args,got) }
	}
}

func TestAORRuntimeBudgetOptIn(t *testing.T) {
	type usage struct {
		StepsSpent         int `json:"steps_spent"`
		StepsReserved      int `json:"steps_reserved"`
		AgentSlotsReserved int `json:"agent_slots_reserved"`
	}
	type budgetReport struct {
		runtimeReport
		Budget usage `json:"budget"`
	}
	full := execute(t, "aor", "runtime", "-workload=join", "-tasks=2", "-step-budget=8", "-agent-budget=4")
	check(t, full, 0, []budgetReport{{runtimeReport{"join", 2, 4, 8, 3, 4, 0, 0, 0}, usage{StepsSpent: 8}}})
	stop := execute(t, "aor", "runtime", "-workload=join", "-tasks=2", "-step-budget=8", "-agent-budget=4", "-cancel-after=1")
	check(t, stop, 130, []budgetReport{{runtimeReport{"join", 2, 3, 1, 0, 0, 0, 3, 0}, usage{StepsSpent: 1}}})
	for _, flags := range [][]string{
		{"-step-budget=7", "-agent-budget=4"},
		{"-step-budget=8", "-agent-budget=3"},
		{"-step-budget=0", "-agent-budget=0"},
		{"-step-budget=8"},
		{"-agent-budget=4"},
	} {
		args := append([]string{"runtime", "-workload=join", "-tasks=2"}, flags...)
		got := execute(t, "aor", args...)
		if got.code != 2 || len(got.stdout) != 0 || len(got.stderr) == 0 {
			t.Fatalf("expected budget failure for %v, got %+v", flags, got)
		}
	}
}
