// kind is where the folder comes from: one that is there, or a new empty one that NightAgent makes.
export type FolderKind = 'folder' | 'empty';
export type ProjectFields = { name: string; id: string; path: string; kind?: FolderKind };
export type Problems = Partial<Record<'from' | 'path' | 'name' | 'id' | 'description', string>>;

export const idWords = 'Small letters, digits and dashes, starting with a letter.';

// The same rule as the service: letters and digits stay, every other run of characters is one dash,
// no dash at either end, 32 characters at most. A name that starts with a digit gives an ID that is refused.
export function idFromName(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+/, '').slice(0, 32).replace(/-+$/, '');
}

const idPattern = /^[a-z][a-z0-9-]{0,31}$/;
export const idIsValid = (id: string) => idPattern.test(id);

// What is wrong before anything is sent, in the order of the fields in the sheet.
export function problemsOf({ name, id, path, kind = 'folder' }: ProjectFields): Problems {
  return {
    ...(kind === 'empty' || path.trim().startsWith('/') ? {} : { path: 'Use a full path that starts with /.' }),
    ...(name.trim() ? {} : { name: 'Give it a name.' }),
    ...(idPattern.test(id) ? {} : { id: idWords })
  };
}

// The sentence of the service ends with a full stop; the words around it must not double it.
export const sentence = (message: string) => `${message.replace(/\.+$/, '')}.`;
