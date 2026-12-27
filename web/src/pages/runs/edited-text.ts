// The edited text of a prompt that is run again, on its way from By prompt to Add a prompt on the Prompts page.
let kept: { hash: string; content: string } | null = null;

export function keepEditedText(hash: string, content?: string) {
  kept = content === undefined ? null : { hash, content };
}

// The text is for the address it was kept for, and is given once.
export function takeEditedText(hash: string): string | null {
  const content = kept?.hash === hash ? kept.content : null;
  kept = null;
  return content;
}
