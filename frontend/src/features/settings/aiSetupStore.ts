import { create } from "zustand";
import { desktopCall, errorText, type Diagnostics, type InstallResult } from "../../api";

let checking: Promise<Diagnostics> | null = null;

interface AISetupState {
  data: Diagnostics | null;
  error: string;
  loading: boolean;
  installing: string;
  installed: InstallResult | null;
  selected: string[] | null;
  rowErrors: Record<string, { action: "install" | "update" | "remove"; message: string }>;
  toggle: (target: string) => void;
  setSelected: (targets: string[]) => void;
  load: () => Promise<Diagnostics>;
  install: (target: "cli") => Promise<void>;
  configure: (targets?: string[]) => Promise<void>;
  applyChange: (target: string, action: "update" | "remove", hash: string) => Promise<boolean>;
}

export const isActionableSkill = (skill: Diagnostics["skills"][string] | undefined) =>
  Boolean(skill && skill.install_mode === "direct" && !skill.current && !skill.modified && skill.status !== "error");

// Diagnostics attributes a shared file to every tool that reads it. Mutations
// and their errors belong to the installation, not each individual reader.
export const skillOwner = (id: string, skill: Diagnostics["skills"][string]) =>
  skill.source === "global" ? "universal" : id;

export const useAISetupStore = create<AISetupState>((set, get) => ({
  data: null, error: "", loading: false, installing: "", installed: null,
  selected: null, rowErrors: {},
  toggle: (target) => {
    if (get().installing) return;
    if (!isActionableSkill(get().data?.skills[target])) return;
    set((state) => ({ selected: (state.selected ?? []).includes(target)
      ? state.selected!.filter((id) => id !== target) : [...(state.selected ?? []), target] }));
  },
  setSelected: (targets) => {
    if (get().installing) return;
    const skills = get().data?.skills;
    const valid = [...new Set(targets)].filter((id) => isActionableSkill(skills?.[id]));
    set({ selected: valid });
  },
  load: () => {
    if (checking) return checking;
    set({ loading: true });
    checking = desktopCall("Diagnostics")
      .then((result) => {
        const data = { ...result, skills: result.skills ?? {} };
        set((state) => ({
          data, error: "",
          selected: state.selected === null
            ? Object.entries(data.skills).filter(([, skill]) => skill.detected && isActionableSkill(skill)).map(([id]) => id)
            : state.selected.filter((id) => isActionableSkill(data.skills[id])),
          rowErrors: state.installing ? state.rowErrors : Object.fromEntries(
            Object.entries(state.rowErrors).filter(([id, failure]) => failure.action === "remove"
              ? data.skills[id]?.status !== "missing" : !data.skills[id]?.current),
          ),
          // Only an independent successful shell check retires a prior PATH failure.
          installed: !state.installing && state.installed?.path_error && data.match && data.cli_source === "shell"
            ? null : state.installed,
        }));
        return data;
      })
      .catch((error) => { set({ error: errorText(error) }); throw error; })
      .finally(() => { checking = null; set({ loading: false }); });
    return checking;
  },
  install: async () => {
    if (get().installing || get().loading) return;
    set({ installing: "cli", error: "", installed: null });
    try {
      const installed = await desktopCall("InstallCLI");
      set({ installed });
      if (checking) await checking;
      await get().load();
      if (installed.path_error) throw new Error(installed.path_error);
      if (!get().data?.match) throw new Error("AI_SETUP_VERIFICATION_FAILED");
    } catch (error) { set({ error: errorText(error) }); }
    finally { set({ installing: "" }); }
  },
  configure: async (targets) => {
    if (get().installing || get().loading) return;
    const skills = get().data?.skills;
    if (!skills) return;
    const chosen = (targets ?? get().selected ?? []).filter((id) => isActionableSkill(skills[id]));
    const owners = new Set(chosen.map((id) => skillOwner(id, skills[id])));
    if (!chosen.length) return;
    set({ installing: "setup-cli", error: "" });
    const failures = { ...get().rowErrors };
    for (const id of owners) delete failures[id];
    try {
      const current = get();
      if (!current.data?.match || current.data.cli_source !== "shell" || current.installed?.path_error) {
        const installed = await desktopCall("InstallCLI");
        set({ installed });
        if (installed.path_error) throw new Error(installed.path_error);
      }
      for (const id of owners) {
        set({ installing: id });
        try { await desktopCall("InstallSkill", id); }
        catch (error) { failures[id] = { action: "install", message: errorText(error) }; }
        set({ rowErrors: { ...failures } });
      }
      set({ installing: "setup-check" });
      // Remounting can start a check during writes; verify with a fresh read.
      if (checking) await checking;
      const data = await get().load();
      for (const id of chosen) {
        const owner = skillOwner(id, skills[id]);
        if ((!data.skills[owner]?.current || !data.skills[id]?.current) && !failures[owner]) {
          failures[owner] = { action: "install", message: "AI_SETUP_VERIFICATION_FAILED" };
        }
      }
      if (!data.match) throw new Error("AI_SETUP_VERIFICATION_FAILED");
    } catch (error) {
      let failure = errorText(error);
      try { if (checking) await checking; await get().load(); }
      catch (refreshError) { failure += " · " + errorText(refreshError); }
      set({ error: failure });
    } finally { set({ installing: "", rowErrors: failures }); }
  },
  applyChange: async (target, action, hash) => {
    if (get().installing || get().loading) return false;
    const originalPath = get().data?.skills[target]?.path;
    set({ installing: target, error: "" });
    try {
      if (action === "update") await desktopCall("UpdateSkill", target, hash);
      else await desktopCall("RemoveSkill", target, hash);
      if (checking) await checking;
      const data = await get().load();
      const skill = data.skills[target];
      // Removing a private copy may reveal an existing shared copy.
      const verified = skill && skill.status !== "error" && (action === "update"
        ? skill.current && skill.path === originalPath
        : skill.status === "missing" || (skill.source === "global" && skill.path !== originalPath));
      if (!verified) throw new Error("AI_SETUP_VERIFICATION_FAILED");
      const rowErrors = { ...get().rowErrors };
      delete rowErrors[target];
      set({ rowErrors });
      return true;
    } catch (error) {
      set((state) => ({ rowErrors: { ...state.rowErrors, [target]: { action, message: errorText(error) } } }));
      return false;
    } finally { set({ installing: "" }); }
  },
}));
