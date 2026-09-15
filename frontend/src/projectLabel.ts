import type { ProjectInfo } from "./types";

// The project picker's two labelling rules, pure so they can be tested:
//
//  - shortPath abbreviates the user's home directory so a row's path stays
//    scannable (macOS /Users/<u>, Linux /home/<u>, Windows <drive>:\Users\<u>);
//  - pickerLabel is what the trigger shows for the current project. The
//    registry lists by name, so two repositories both named "api" are
//    indistinguishable there — for those the parent folder is prefixed
//    ("work/api"), and only for those: a unique name stays a bare name.
export const shortPath = (p: string) =>
  p.replace(/^(\/(Users|home)\/[^/]+|[A-Za-z]:\\Users\\[^\\]+)/, "~");

const parentOf = (p: string) => {
  const parts = p.split(/[\\/]+/).filter(Boolean);
  return parts.length >= 2 ? parts[parts.length - 2] : "";
};

export function pickerLabel(projects: ProjectInfo[], current: ProjectInfo): string {
  const collides = projects.some((p) => p.id !== current.id && p.name === current.name);
  if (!collides) return current.name;
  const parent = parentOf(current.path);
  return parent ? `${parent}/${current.name}` : current.name;
}
