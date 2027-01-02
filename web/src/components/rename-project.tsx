import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { type Project, api } from "../lib/api";
import { sessionKey } from "../lib/session";
import { Button, Dialog, ErrorNote } from "./ui";

/** What a new project is called until someone names it. Never shown in a code email. */
export const DEFAULT_NAME = "My first project";

/** Renames a project, showing the subject line the new name produces. */
export function RenameProject({ project, open, onClose }: { project: Project; open: boolean; onClose: () => void }) {
  return (
    <Dialog open={open} onClose={onClose} title="Rename project">
      {/* Mounted only while open, so it always starts from the current name. */}
      <Form project={project} onClose={onClose} />
    </Dialog>
  );
}

function Form({ project, onClose }: { project: Project; onClose: () => void }) {
  const client = useQueryClient();
  const [name, setName] = useState(project.name === DEFAULT_NAME ? "" : project.name);
  const rename = useMutation({
    mutationFn: () => api<Project>("POST", `/projects/${project.id}/rename`, { name }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: sessionKey });
      onClose();
    },
  });
  const shown = name.trim().replace(/\s+/g, " ");

  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        rename.mutate();
      }}
    >
      <label htmlFor="project-name" className="mb-1 block font-medium">
        Name
      </label>
      <input
        id="project-name"
        autoFocus
        required
        maxLength={40}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          rename.reset(); // the refusal was about the old text
        }}
        placeholder="Acme"
        aria-describedby="project-name-help"
        className="h-9 w-full rounded-control border border-border-strong bg-surface px-2.5 placeholder:text-muted"
      />
      <p id="project-name-help" className="mt-1 text-[12px] text-muted">
        Use the name of your app. The people you verify see it in the code email.
      </p>
      <div className="mt-4">
        {rename.error ? (
          <ErrorNote error={rename.error} />
        ) : (
          <div className="rounded-control border border-border bg-sunken px-3 py-2">
            <p className="text-[12px] text-muted">Subject line</p>
            <p className="mt-0.5 font-medium break-words">482917 is your {shown && `${shown} `}verification code</p>
          </div>
        )}
      </div>
      <div className="mt-5 flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" variant="primary" busy={rename.isPending} disabled={!shown}>
          Save name
        </Button>
      </div>
    </form>
  );
}
