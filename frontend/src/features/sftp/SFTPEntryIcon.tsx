import type { SFTPEntry } from "../../api";
import { Icon } from "../../shared/ui/Icon";
export function SFTPEntryIcon({entry}: {entry:SFTPEntry}) {
    if (entry.type === "dir") return <Icon name="folder" className="sm sftp-icon-dir" />;
    if (entry.type === "symlink") {
      return (
        <Icon
          name={entry.target_type === "dir" ? "folderOpen" : "link"}
          className={`sm ${entry.target_type === "broken" ? "sftp-icon-broken" : "sftp-icon-link"}`}
        />
      );
    }
    return <Icon name="file" className="sm sftp-icon-file" />;
  }
