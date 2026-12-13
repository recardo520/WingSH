package protocol

// ExecInterpreterArgs is the stdin protocol, not a user supplied argument list.
func ExecInterpreterArgs(interpreter string) ([]string, error) {
	switch interpreter {
	case "/bin/sh", "/usr/bin/sh", "/bin/bash", "/usr/bin/bash":
		return []string{"-s"}, nil
	case "/usr/bin/python3", "/usr/local/bin/python3":
		return []string{"-"}, nil
	default:
		return nil, Fail("CAPABILITY_UNSUPPORTED", "exec 解释器仅支持系统 sh、bash 或 python3 的 stdin 协议")
	}
}

type ExecEvidence struct {
	Supervisor         string `json:"supervisor"`
	Unit               string `json:"unit,omitempty"`
	UnitResult         string `json:"unit_result,omitempty"`
	StopRequested      bool   `json:"stop_requested"`
	StopSucceeded      *bool  `json:"stop_succeeded"`
	ProcessTreeCleared *bool  `json:"process_tree_cleared"`
	CommandExitCode    *int   `json:"command_exit_code"`
	Message            string `json:"message,omitempty"`
}
