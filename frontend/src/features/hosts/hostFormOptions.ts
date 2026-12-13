import { tr } from "../../shared/i18n";

export const DEFAULT_BASIC_INSPECT = ["disk", "memory", "service", "pulse"];

export const ALL_INSPECT_KINDS: string[] = [
  "disk",
  "memory",
  "service",
  "pulse",
  "logs",
  "processes",
  "containers",
];

export function getInspectOptions(): ReadonlyArray<readonly [string, string]> {
  return [
    ["disk", tr("磁盘空间（基础）", "Disk usage (basic)")],
    ["memory", tr("内存占用（基础）", "Memory usage (basic)")],
    ["service", tr("服务状态（基础）", "Service status (basic)")],
    ["pulse", tr("CPU 与系统负载（基础）", "CPU & load (basic)")],
    ["logs", tr("业务日志（含敏感信息）", "Application logs (sensitive)")],
    ["processes", tr("进程列表（含敏感信息）", "Processes (sensitive)")],
    ["containers", tr("容器列表（含敏感信息）", "Containers (sensitive)")],
  ];
}
