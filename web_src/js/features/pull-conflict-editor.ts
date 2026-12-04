import {GET, POST} from '../modules/fetch.ts';
import {registerGlobalInitFunc} from '../modules/observer.ts';

type ConflictFileResponse = {path: string, content: string};

class PullConflictEditor {
  private readonly el: HTMLElement;
  private readonly files: string[];
  private readonly fileURL: string;
  private readonly submitURL: string;
  private readonly list: HTMLElement;
  private readonly submitButton: HTMLButtonElement;
  private readonly status: HTMLElement;
  private readonly editors = new Map<string, {textarea: HTMLTextAreaElement, deleteCheckbox: HTMLInputElement}>();

  constructor(el: HTMLElement) {
    this.el = el;
    this.files = JSON.parse(el.getAttribute('data-pull-conflict-files')!);
    this.fileURL = el.getAttribute('data-pull-conflict-file-url')!;
    this.submitURL = el.getAttribute('data-pull-conflict-submit-url')!;
    this.list = el.querySelector<HTMLElement>('[data-pull-conflict-file-list]')!;
    this.submitButton = el.querySelector<HTMLButtonElement>('[data-pull-conflict-submit]')!;
    this.status = el.querySelector<HTMLElement>('[data-pull-conflict-status]')!;
  }

  init() {
    const toggle = this.el.parentElement?.querySelector<HTMLButtonElement>('[data-pull-conflict-editor-toggle]');
    toggle?.addEventListener('click', async () => {
      this.el.classList.toggle('tw-hidden');
      if (!this.editors.size) await this.loadFiles();
    });
    this.el.querySelector('[data-pull-conflict-cancel]')?.addEventListener('click', () => this.el.classList.add('tw-hidden'));
    this.submitButton.addEventListener('click', async () => {
      await this.submit();
    });
  }

  private async loadFiles() {
    this.submitButton.disabled = true;
    this.status.textContent = 'Loading conflicted files…';
    try {
      const results = await Promise.all(this.files.map(async (path) => {
        const response = await GET(`${this.fileURL}?${new URLSearchParams({path})}`);
        if (!response.ok) throw new Error(`Could not load ${path}: HTTP ${response.status}`);
        return await response.json() as ConflictFileResponse;
      }));
      for (const file of results) this.addFileEditor(file);
      this.submitButton.disabled = false;
      this.status.textContent = '';
    } catch (error) {
      this.status.textContent = error instanceof Error ? error.message : String(error);
    }
  }

  private addFileEditor(file: ConflictFileResponse) {
    const section = document.createElement('section');
    section.className = 'tw-flex tw-flex-col tw-gap-2';
    const heading = document.createElement('h4');
    heading.className = 'tw-font-semibold tw-break-all';
    heading.textContent = file.path;
    const textarea = document.createElement('textarea');
    textarea.className = 'textarea tw-font-mono';
    textarea.rows = 14;
    textarea.spellcheck = false;
    textarea.value = file.content;
    textarea.setAttribute('aria-label', `Resolved content for ${file.path}`);
    const deleteLabel = document.createElement('label');
    deleteLabel.className = 'checkbox-label';
    const deleteCheckbox = document.createElement('input');
    deleteCheckbox.type = 'checkbox';
    const deleteText = document.createElement('span');
    deleteText.textContent = 'Delete this file in the merge result';
    deleteLabel.append(deleteCheckbox, deleteText);
    deleteCheckbox.addEventListener('change', () => {
      textarea.disabled = deleteCheckbox.checked
    });
    section.append(heading, textarea, deleteLabel);
    this.list.append(section);
    this.editors.set(file.path, {textarea, deleteCheckbox});
  }

  private async submit() {
    if (this.editors.size !== this.files.length) return;
    this.submitButton.disabled = true;
    this.status.textContent = 'Creating conflict-resolution commit…';
    const files = this.files.map((path) => {
      const editor = this.editors.get(path)!;
      return {path, content: editor.textarea.value, delete: editor.deleteCheckbox.checked};
    });
    const message = this.el.querySelector<HTMLInputElement>('[data-pull-conflict-commit-message]')!.value;
    try {
      const response = await POST(this.submitURL, {data: {files, message}});
      if (!response.ok) {
        let body: {message?: string, errorMessage?: string} | null = null;
        try {
          body = await response.json() as {message?: string, errorMessage?: string};
        } catch {
          // The response may not contain JSON.
        }
        throw new Error(body?.message || body?.errorMessage || `Conflict resolution failed: HTTP ${response.status}`);
      }
      this.status.textContent = 'Conflict resolution committed. Reloading…';
      window.location.reload();
    } catch (error) {
      this.status.textContent = error instanceof Error ? error.message : String(error);
      this.submitButton.disabled = false;
    }
  }
}

registerGlobalInitFunc('initPullConflictEditor', (el: HTMLElement) => new PullConflictEditor(el).init());
