// kind is where the folder comes from: one that is there, or a new empty one that NightAgent makes.
export type FolderKind = 'folder' | 'empty';
export type ProjectFields = { name: string; id: string; path: string; kind?: FolderKind; temporary?: { on: boolean; days: string } };
export type Problems = Partial<Record<'from' | 'path' | 'name' | 'id' | 'description' | 'temporary', string>>;

export const daysWords = 'A whole number from 1 to 365.';
export const daysAreValid = (days: string) => /^\d+$/.test(days.trim()) && Number(days.trim()) >= 1 && Number(days.trim()) <= 365;
// "1 day before" or "2 days before", for the help under the days of a temporary project.
export const warnWords = (warn: number) => `You get a warning ${warn === 1 ? '1 day' : `${warn} days`} before the end. After the end the folder moves to the trash, from where it can come back.`;
export const temporaryHelp = 'NightAgent warns you when nobody has used it for some days.';

export const idWords = 'Small letters, digits and dashes, starting with a letter.';

// The same rule as the service: letters and digits stay, every other run of characters is one dash,
// no dash at either end, 32 characters at most. A name that starts with a digit gives an ID that is refused.
export function idFromName(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+/, '').slice(0, 32).replace(/-+$/, '');
}

const idPattern = /^[a-z][a-z0-9-]{0,31}$/;
export const idIsValid = (id: string) => idPattern.test(id);

// What is wrong before anything is sent, in the order of the fields in the sheet.
export function problemsOf({ name, id, path, kind = 'folder', temporary }: ProjectFields): Problems {
  return {
    ...(kind === 'empty' || path.trim().startsWith('/') ? {} : { path: 'Use a full path that starts with /.' }),
    ...(name.trim() ? {} : { name: 'Give it a name.' }),
    ...(idPattern.test(id) ? {} : { id: idWords }),
    ...(kind === 'empty' && temporary?.on && !daysAreValid(temporary.days) ? { temporary: daysWords } : {})
  };
}

// The sentence of the service ends with a full stop; the words around it must not double it.
export const sentence = (message: string) => `${message.replace(/\.+$/, '')}.`;
