import {GET, POST} from '../modules/fetch.ts';
import {registerGlobalInitFunc} from '../modules/observer.ts';
import {buildLanguageDescriptions, importCodemirror} from '../modules/codeeditor/main.ts';
import type {EditorView} from '@codemirror/view';

type ConflictFileResponse = {path: string, content: string};
type EditorSegment = {textarea: HTMLTextAreaElement, view?: EditorView};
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
  private cmPromise: ReturnType<typeof importCodemirror> | undefined;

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
      for (const file of results) await this.addFileEditor(file);
      this.submitButton.disabled = false;
      this.status.textContent = '';
    } catch (error) {
      this.status.textContent = error instanceof Error ? error.message : String(error);
    }
  }

  private parseSegments(content: string): Array<{content: string, head?: string, base?: string}> {
    const lines = content.match(/[^\n]*\n|[^\n]+$/g) || [];
    const segments: Array<{content: string, head?: string, base?: string}> = [];
    let plainStart = 0;
    let index = 0;

    // Parse in one pass. Match the marker width as well as the marker type:
    // merge-file can widen markers when the file itself contains marker-like
    // lines, and a simple startsWith('=======') can mistake file content for
    // the separator.
    while (index < lines.length) {
      const startMatch = lines[index].match(/^(<{7,}) .*(?:\r?\n)?$/);
      if (!startMatch) {
        index++;
        continue;
      }

      const markerWidth = startMatch[1].length;
      let separator = -1;
      let end = -1;

      for (let candidate = index + 1; candidate < lines.length; candidate++) {
        const line = lines[candidate];
        if (line.match(new RegExp(`^<{\u007b7,\u007d} .*(?:\\r?\\n)?import {GET, POST} from '../modules/fetch.ts';
import {registerGlobalInitFunc} from '../modules/observer.ts';
import {buildLanguageDescriptions, importCodemirror} from '../modules/codeeditor/main.ts';
import type {EditorView} from '@codemirror/view';

type ConflictFileResponse = {path: string, content: string};
type EditorSegment = {textarea: HTMLTextAreaElement, view?: EditorView};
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
  private cmPromise: ReturnType<typeof importCodemirror> | undefined;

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
      for (const file of results) await this.addFileEditor(file);
      this.submitButton.disabled = false;
      this.status.textContent = '';
    } catch (error) {
      this.status.textContent = error instanceof Error ? error.message : String(error);
    }
  }

))) {
          // A new opening marker before the separator means this candidate
          // was not a complete conflict block. Start parsing at the new one.
          index = candidate;
          break;
        }
        const separatorMatch = line.match(/^(={7,})(?:\r?\n)?$/);
        if (separatorMatch && separatorMatch[1].length === markerWidth) {
          separator = candidate;
          break;
        }
      }

      if (separator < 0) {
        if (index === plainStart || !lines[index].match(/^(<{7,}) .*(?:\r?\n)?$/)) index++;
        else index++;
        continue;
      }

      for (let candidate = separator + 1; candidate < lines.length; candidate++) {
        const line = lines[candidate];
        const endMatch = line.match(/^(>{7,}) .*(?:\r?\n)?$/);
        if (endMatch && endMatch[1].length === markerWidth) {
          end = candidate;
          break;
        }
        if (line.match(/^(<{7,}) .*(?:\r?\n)?$/)) break;
      }

      if (end < 0) {
        index++;
        continue;
      }

      if (index > plainStart) {
        segments.push({content: lines.slice(plainStart, index).join('')});
      }
      segments.push({
        content: '',
        head: lines.slice(index + 1, separator).join(''),
        base: lines.slice(separator + 1, end).join(''),
      });
      index = end + 1;
      plainStart = index;
    }

    if (plainStart < lines.length || !segments.length) {
      segments.push({content: lines.slice(plainStart).join('')});
    }
    return segments;
  }

  private async createCodeEditor(textarea: HTMLTextAreaElement, filename: string, parent: HTMLElement): Promise<EditorView> {
    this.cmPromise ??= importCodemirror();
    const cm = await this.cmPromise;
    const descriptions = buildLanguageDescriptions(cm);
    const language = cm.language.LanguageDescription.matchFilename(descriptions, filename);
    const loadedLanguage = language ? await language.load() : null;
    const container = document.createElement('div');
    container.className = 'code-editor-container';
    container.setAttribute('data-language', language?.name.toLowerCase() || '');
    parent.insertBefore(container, textarea);
    textarea.hidden = true;

    const view = new cm.view.EditorView({
      doc: textarea.value,
      parent: container,
      extensions: [
        cm.view.lineNumbers(),
        cm.view.highlightActiveLineGutter(),
        cm.view.highlightActiveLine(),
        cm.view.highlightSpecialChars(),
        cm.view.drawSelection(),
        cm.view.dropCursor(),
        cm.view.rectangularSelection(),
        cm.view.keymap.of([
          ...cm.vscodeKeymap.vscodeKeymap,
          ...cm.search.searchKeymap,
          cm.commands.indentWithTab,
        ]),
        cm.state.EditorState.allowMultipleSelections.of(true),
        cm.language.indentOnInput(),
        cm.language.syntaxHighlighting(cm.highlight.classHighlighter),
        cm.language.bracketMatching(),
        cm.commands.history(),
        cm.view.EditorView.lineWrapping,
        loadedLanguage ?? [],
        cm.view.EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            textarea.value = update.state.doc.toString();
            textarea.dispatchEvent(new Event('change', {bubbles: true}));
          }
        }),
      ],
    });
    view.dom.style.height = 'auto';
    view.dom.style.minHeight = '5rem';
    view.dom.style.maxHeight = '22rem';
    view.dom.style.overflowY = 'auto';
    return view;
  }

  private async addFileEditor(file: ConflictFileResponse) {
    const section = document.createElement('section');
    section.className = 'tw-flex tw-flex-col tw-gap-3 tw-border tw-rounded tw-p-3';
    const heading = document.createElement('h4');
    heading.className = 'tw-font-semibold tw-break-all';
    heading.textContent = file.path;
    section.append(heading);
    const segments: EditorSegment[] = [];
    for (const segment of this.parseSegments(file.content)) {
      const block = document.createElement('div');
      block.className = 'tw-flex tw-flex-col tw-gap-2';
      const textarea = document.createElement('textarea');
      const editorSegment: EditorSegment = {textarea};
      textarea.className = 'textarea tw-font-mono';
      textarea.rows = Math.max(3, Math.min(12, segment.content.split('\n').length));
      textarea.spellcheck = false;
      textarea.value = segment.head === undefined ? segment.content : segment.head;
      textarea.defaultValue = textarea.value;
      textarea.setAttribute('aria-label', `Resolved content for ${file.path}`);
      block.append(textarea);
      if (segment.head !== undefined && segment.base !== undefined) {
        block.classList.add('tw-rounded', 'tw-border', 'tw-p-3');
        const comparison = document.createElement('div');
        comparison.className = 'tw-grid tw-grid-cols-1 md:tw-grid-cols-2 tw-gap-3';

        const sourcePanel = document.createElement('div');
        sourcePanel.className = 'tw-min-w-0 tw-flex tw-flex-col tw-gap-2';
        const sourceHeading = document.createElement('strong');
        sourceHeading.className = 'tw-text-sm tw-text-green-600';
        sourceHeading.textContent = `Source: ${this.sourceBranch}`;
        const sourceContent = document.createElement('pre');
        sourceContent.className = 'tw-overflow-auto tw-whitespace-pre-wrap tw-break-words tw-rounded tw-border tw-p-3 tw-font-mono tw-text-sm';
        sourceContent.style.maxHeight = '18rem';
        sourceContent.textContent = segment.head;

        const targetPanel = document.createElement('div');
        targetPanel.className = 'tw-min-w-0 tw-flex tw-flex-col tw-gap-2';
        const targetHeading = document.createElement('strong');
        targetHeading.className = 'tw-text-sm tw-text-blue-600';
        targetHeading.textContent = `Target: ${this.targetBranch}`;
        const targetContent = document.createElement('pre');
        targetContent.className = 'tw-overflow-auto tw-whitespace-pre-wrap tw-break-words tw-rounded tw-border tw-p-3 tw-font-mono tw-text-sm';
        targetContent.style.maxHeight = '18rem';
        targetContent.textContent = segment.base;

        const useHead = document.createElement('button');
        useHead.type = 'button';
        useHead.className = 'ui button';
        useHead.textContent = 'Source übernehmen →';
        const useBase = document.createElement('button');
        useBase.type = 'button';
        useBase.className = 'ui button';
        useBase.textContent = '← Target übernehmen';
        sourcePanel.append(sourceHeading, sourceContent, useHead);
        targetPanel.append(targetHeading, targetContent, useBase);
        comparison.append(sourcePanel, targetPanel);

        const resultHeading = document.createElement('strong');
        resultHeading.className = 'tw-text-sm';
        resultHeading.textContent = 'Merge-Ergebnis (editierbar)';
        block.prepend(comparison, resultHeading);
        useHead.addEventListener('click', () => {
          const view = editorSegment.view;
          if (view) view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: segment.head!}});
          else textarea.value = segment.head!;
        });
        useBase.addEventListener('click', () => {
          const view = editorSegment.view;
          if (view) view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: segment.base!}});
          else textarea.value = segment.base!;
        });
      }
      section.append(block);
      editorSegment.view = await this.createCodeEditor(textarea, file.path, block);
      segments.push(editorSegment);
    }
    const deleteLabel = document.createElement('label');
    deleteLabel.className = 'checkbox-label';
    const deleteCheckbox = document.createElement('input');
    deleteCheckbox.type = 'checkbox';
    const deleteText = document.createElement('span');
    deleteText.textContent = 'Delete this file in the merge result';
    deleteLabel.append(deleteCheckbox, deleteText);
    deleteCheckbox.addEventListener('change', () => {
      for (const segment of segments) {
        segment.textarea.disabled = deleteCheckbox.checked;
        if (segment.view) segment.view.contentDOM.contentEditable = String(!deleteCheckbox.checked);
      }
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
        content: editor.segments.map((segment) => segment.view?.state.doc.toString() ?? segment.textarea.value).join(''),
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
