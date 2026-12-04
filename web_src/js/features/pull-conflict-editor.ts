import {GET, POST} from '../modules/fetch.ts';
import {registerGlobalInitFunc} from '../modules/observer.ts';

type ConflictFileResponse = {path: string, content: string};
type EditorSegment = {textarea: HTMLTextAreaElement};
type FileEditor = {segments: EditorSegment[], deleteCheckbox: HTMLInputElement};

class PullConflictEditor {
  private readonly el: HTMLElement;
  private readonly files: string[];
  private readonly fileURL: string;
  private readonly submitURL: string;
  private readonly list: HTMLElement;
  private readonly submitButton: HTMLButtonElement;
  private readonly status: HTMLElement;
  private readonly sourceBranch: string;
  private readonly targetBranch: string;
  private readonly editors = new Map<string, FileEditor>();

  constructor(el: HTMLElement) {
    this.el = el;
    this.files = JSON.parse(el.getAttribute('data-pull-conflict-files')!);
    this.fileURL = el.getAttribute('data-pull-conflict-file-url')!;
    this.submitURL = el.getAttribute('data-pull-conflict-submit-url')!;
    this.sourceBranch = el.getAttribute('data-pull-conflict-head-branch') || 'source branch';
    this.targetBranch = el.getAttribute('data-pull-conflict-base-branch') || 'target branch';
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

  private parseSegments(content: string): Array<{content: string, head?: string, base?: string}> {
    const lines = content.match(/[^\n]*\n|[^\n]+$/g) || [];
    const segments: Array<{content: string, head?: string, base?: string}> = [];
    let plain = '';
    let index = 0;
    while (index < lines.length) {
      if (!lines[index].startsWith('<<<<<<< ')) {
        plain += lines[index++];
        continue;
      }
      const separator = lines.findIndex((line, i) => i > index && line.startsWith('======='));
      const end = separator < 0 ? -1 : lines.findIndex((line, i) => i > separator && line.startsWith('>>>>>>> '));
      if (separator < 0 || end < 0) {
        plain += lines[index++];
        continue;
      }
      if (plain) {
        segments.push({content: plain});
        plain = '';
      }
      segments.push({
        content: '',
        head: lines.slice(index + 1, separator).join(''),
        base: lines.slice(separator + 1, end).join(''),
      });
      index = end + 1;
    }
    if (plain || !segments.length) segments.push({content: plain});
    return segments;
  }

  private addFileEditor(file: ConflictFileResponse) {
    const section = document.createElement('section');
    section.className = 'tw-flex tw-flex-col tw-gap-3';
    const heading = document.createElement('h4');
    heading.className = 'tw-font-semibold tw-break-all';
    heading.textContent = file.path;
    section.append(heading);
    const segments: EditorSegment[] = [];
    for (const segment of this.parseSegments(file.content)) {
      const textarea = document.createElement('textarea');
      textarea.className = 'textarea tw-font-mono';
      textarea.rows = Math.max(3, Math.min(12, segment.content.split('\n').length));
      textarea.spellcheck = false;
      textarea.value = segment.head === undefined ? segment.content : segment.head;
      textarea.setAttribute('aria-label', `Resolved content for ${file.path}`);
      segments.push({textarea});
      if (segment.head !== undefined && segment.base !== undefined) {
        const conflict = document.createElement('div');
        conflict.className = 'tw-flex tw-flex-col tw-gap-2 tw-rounded tw-border tw-p-3';
        const label = document.createElement('strong');
        label.textContent = 'Choose a version for this conflict';
        const actions = document.createElement('div');
        actions.className = 'tw-flex tw-flex-wrap tw-gap-2';
        const useHead = document.createElement('button');
        useHead.type = 'button';
        useHead.className = 'ui button';
        useHead.textContent = `Use source: ${this.sourceBranch}`;
        useHead.addEventListener('click', () => textarea.value = segment.head!);
        const useBase = document.createElement('button');
        useBase.type = 'button';
        useBase.className = 'ui button';
        useBase.textContent = `Use target: ${this.targetBranch}`;
        useBase.addEventListener('click', () => textarea.value = segment.base!);
        actions.append(useHead, useBase);
        conflict.append(label, actions, textarea);
        section.append(conflict);
      } else {
        section.append(textarea);
      }
    }
    const deleteLabel = document.createElement('label');
    deleteLabel.className = 'checkbox-label';
    const deleteCheckbox = document.createElement('input');
    deleteCheckbox.type = 'checkbox';
    const deleteText = document.createElement('span');
    deleteText.textContent = 'Delete this file in the merge result';
    deleteLabel.append(deleteCheckbox, deleteText);
    deleteCheckbox.addEventListener('change', () => {
      for (const segment of segments) segment.textarea.disabled = deleteCheckbox.checked;
    });
    section.append(deleteLabel);
    this.list.append(section);
    this.editors.set(file.path, {segments, deleteCheckbox});
  }

  private async submit() {
    if (this.editors.size !== this.files.length) return;
    this.submitButton.disabled = true;
    this.status.textContent = 'Creating conflict-resolution commit…';
    const files = this.files.map((path) => {
      const editor = this.editors.get(path)!;
      return {
        path,
        content: editor.segments.map((segment) => segment.textarea.value).join(''),
        delete: editor.deleteCheckbox.checked,
      };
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
