import {GET, POST} from '../modules/fetch.ts';
import {registerGlobalInitFunc} from '../modules/observer.ts';
import {buildLanguageDescriptions, importCodemirror} from '../modules/codeeditor/main.ts';
import type {EditorView} from '@codemirror/view';

type ConflictFileResponse = {path: string, content: string};
type EditorSegment = {textarea: HTMLTextAreaElement, view?: EditorView};
type FileEditor = {segments: EditorSegment[], deleteCheckbox: HTMLInputElement, undoButton: HTMLButtonElement, redoButton: HTMLButtonElement, resolveButton: HTMLButtonElement, statusLabel: HTMLElement, navStatus: HTMLElement, resolved: boolean};

const countConflictMarkers = (content: string) => content.match(/^<{7,} .+$/gm)?.length ?? 0;
const hasConflictMarkers = (content: string) => /^(?:<{7,} .+|={7,}|>{7,} .+)$/m.test(content);

class PullConflictEditor {
  private readonly el: HTMLElement;
  private readonly files: string[];
  private readonly fileURL: string;
  private readonly submitURL: string;
  private readonly list: HTMLElement;
  private readonly submitButton: HTMLButtonElement;
  private readonly status: HTMLElement;
  private fileNavigation!: HTMLElement;
  private filePanels!: HTMLElement;
  private activeFilePath: string | undefined;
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
    this.list.replaceChildren();
    this.list.className = 'tw-flex tw-flex-row tw-items-start tw-gap-4';
    this.fileNavigation = document.createElement('nav');
    this.fileNavigation.className = 'tw-flex tw-flex-col tw-gap-1 tw-w-64 tw-shrink-0';
    this.fileNavigation.setAttribute('aria-label', 'Conflicted files');
    this.filePanels = document.createElement('div');
    this.filePanels.className = 'tw-flex-1 tw-min-w-0';
    this.list.append(this.fileNavigation, this.filePanels);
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

  private async createCodeEditor(textarea: HTMLTextAreaElement, filename: string, parent: HTMLElement, undoButton: HTMLButtonElement, redoButton: HTMLButtonElement, onDocumentChange: () => void): Promise<EditorView> {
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
    textarea.style.display = 'none';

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
        (() => {
          type ConflictRange = {from: number, to: number, current: string, incoming: string};
          const findConflicts = (source: string): ConflictRange[] => {
            const lines = source.match(/[^\n]*\n|[^\n]+$/g) || [];
            const offsets: number[] = [];
            let offset = 0;
            for (const line of lines) {
              offsets.push(offset);
              offset += line.length;
            }
            const conflicts: ConflictRange[] = [];
            for (let start = 0; start < lines.length; start++) {
              if (!/^<{7,} .*(?:\r?\n)?$/.test(lines[start])) continue;
              let separator = -1;
              for (let i = start + 1; i < lines.length; i++) {
                if (/^={7,}(?:\r?\n)?$/.test(lines[i])) {
                  separator = i;
                  break;
                }
                if (/^<{7,} .*(?:\r?\n)?$/.test(lines[i])) break;
              }
              if (separator < 0) continue;
              let end = -1;
              for (let i = separator + 1; i < lines.length; i++) {
                if (/^>{7,} .*(?:\r?\n)?$/.test(lines[i])) {
                  end = i;
                  break;
                }
                if (/^<{7,} .*(?:\r?\n)?$/.test(lines[i])) break;
              }
              if (end < 0) continue;
              conflicts.push({
                from: offsets[start],
                to: offsets[end] + lines[end].length,
                current: lines.slice(start + 1, separator).join(''),
                incoming: lines.slice(separator + 1, end).join(''),
              });
              start = end;
            }
            return conflicts;
          };

          class ConflictActions extends cm.view.WidgetType {
            constructor(readonly conflict: ConflictRange) {
              super();
            }

            eq(other: ConflictActions) {
              return this.conflict.from === other.conflict.from &&
                this.conflict.to === other.conflict.to &&
                this.conflict.current === other.conflict.current &&
                this.conflict.incoming === other.conflict.incoming;
            }

            toDOM(view: EditorView) {
              const toolbar = document.createElement('div');
              toolbar.className = 'cm-conflict-actions tw-flex tw-flex-wrap tw-items-center tw-gap-2 tw-py-2';
              toolbar.setAttribute('contenteditable', 'false');

              const addAction = (label: string, content: string, title: string) => {
                const button = document.createElement('button');
                button.type = 'button';
                button.className = 'ui mini button';
                button.textContent = label;
                button.title = title;
                button.addEventListener('mousedown', (event) => event.preventDefault());
                button.addEventListener('click', () => {
                  view.dispatch({
                    changes: {
                      from: this.conflict.from,
                      to: this.conflict.to,
                      insert: content,
                    },
                  });
                });
                toolbar.append(button);
              };

              addAction('Accept current change', this.conflict.current, 'Accept current change from the head branch');
              addAction('Accept incoming change', this.conflict.incoming, 'Accept incoming change from the base branch');
              const both = this.conflict.current +
                (this.conflict.current && this.conflict.incoming &&
                  !this.conflict.current.endsWith('\n') && !this.conflict.current.endsWith('\r') ? '\n' : '') +
                this.conflict.incoming;
              addAction('Accept both changes', both, 'Accept both changes');
              return toolbar;
            }

            ignoreEvent() {
              return true;
            }
          }

          return cm.state.StateField.define({
            create: (state) => cm.view.Decoration.set(
              findConflicts(state.doc.toString()).map((conflict) =>
                cm.view.Decoration.widget({widget: new ConflictActions(conflict), side: -1, block: true}).range(conflict.from),
              ),
              true,
            ),
            update: (decorations, transaction) => transaction.docChanged
              ? cm.view.Decoration.set(
                findConflicts(transaction.state.doc.toString()).map((conflict) =>
                  cm.view.Decoration.widget({widget: new ConflictActions(conflict), side: -1, block: true}).range(conflict.from),
                ),
                true,
              )
              : decorations,
            provide: (field) => cm.view.EditorView.decorations.from(field),
          });
        })(),
        cm.view.EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            textarea.value = update.state.doc.toString();
            textarea.dispatchEvent(new Event('change', {bubbles: true}));
            onDocumentChange();
          }
          undoButton.disabled = cm.commands.undoDepth(update.state) === 0;
          redoButton.disabled = cm.commands.redoDepth(update.state) === 0;
        }),
      ],
    });
    undoButton.addEventListener('click', () => cm.commands.undo(view));
    redoButton.addEventListener('click', () => cm.commands.redo(view));
    undoButton.disabled = cm.commands.undoDepth(view.state) === 0;
    redoButton.disabled = cm.commands.redoDepth(view.state) === 0;
    view.dom.style.height = 'auto';
    view.dom.style.minHeight = '5rem';
    view.dom.style.maxHeight = '22rem';
    view.dom.style.overflowY = 'auto';
    return view;
  }

  private async addFileEditor(file: ConflictFileResponse) {
    const section = document.createElement('section');
    section.className = 'tw-flex tw-flex-col tw-gap-3 tw-border tw-rounded tw-p-3';
    section.classList.add('tw-hidden');
    section.setAttribute('aria-label', `Conflict editor for ${file.path}`);
    const heading = document.createElement('h4');
    heading.className = 'tw-font-semibold tw-break-all';
    heading.textContent = file.path;
    section.append(heading);

    // Keep the complete file in one editor so conflict actions appear inline
    // at each marker, matching the interaction in GitHub's conflict editor.
    const historyToolbar = document.createElement('div');
    historyToolbar.className = 'tw-flex tw-items-center tw-gap-2';
    const undoButton = document.createElement('button');
    undoButton.type = 'button';
    undoButton.className = 'ui mini button';
    undoButton.textContent = 'Undo';
    undoButton.disabled = true;
    undoButton.title = 'Undo the last editor change (Ctrl+Z)';
    const redoButton = document.createElement('button');
    redoButton.type = 'button';
    redoButton.className = 'ui mini button';
    redoButton.textContent = 'Redo';
    redoButton.disabled = true;
    redoButton.title = 'Redo the last undone editor change (Ctrl+Shift+Z)';
    historyToolbar.append(undoButton, redoButton);
    const statusLabel = document.createElement('span');
    statusLabel.className = 'tw-text-secondary tw-text-sm tw-ml-auto';
    statusLabel.textContent = 'Unresolved';
    const resolveButton = document.createElement('button');
    resolveButton.type = 'button';
    resolveButton.className = 'ui mini positive button';
    resolveButton.textContent = 'Mark as resolved';
    resolveButton.disabled = true;
    historyToolbar.append(statusLabel, resolveButton);
    section.append(historyToolbar);

    const textarea = document.createElement('textarea');
    textarea.className = 'textarea tw-font-mono';
    textarea.rows = Math.max(8, Math.min(24, file.content.split('\n').length));
    textarea.spellcheck = false;
    textarea.value = file.content;
    textarea.defaultValue = file.content;
    textarea.setAttribute('aria-label', `Conflict resolution for ${file.path}`);
    section.append(textarea);

    const editorSegment: EditorSegment = {textarea};
    const navStatus = document.createElement('span');
    navStatus.className = 'tw-ml-auto tw-text-xs';
    const fileEditor: FileEditor = {segments: [editorSegment], deleteCheckbox: undefined as unknown as HTMLInputElement, undoButton, redoButton, resolveButton, statusLabel, navStatus, resolved: false};
    editorSegment.view = await this.createCodeEditor(textarea, file.path, section, undoButton, redoButton, () => {
      fileEditor.resolved = false;
      this.updateFileStatus(file.path);
    });

    const deleteLabel = document.createElement('label');
    deleteLabel.className = 'checkbox-label';
    const deleteCheckbox = document.createElement('input');
    deleteCheckbox.type = 'checkbox';
    const deleteText = document.createElement('span');
    deleteText.textContent = 'Delete this file in the merge result';
    deleteLabel.append(deleteCheckbox, deleteText);
    deleteCheckbox.addEventListener('change', () => {
      textarea.disabled = deleteCheckbox.checked;
      if (editorSegment.view) editorSegment.view.contentDOM.contentEditable = String(!deleteCheckbox.checked);
      this.updateFileStatus(file.path);
    });
    section.append(deleteLabel);
    this.filePanels.append(section);

    const fileButton = document.createElement('button');
    fileButton.type = 'button';
    fileButton.className = 'ui button tw-w-full tw-text-left tw-justify-start tw-break-all';
    fileButton.textContent = file.path;
    fileButton.title = file.path;
    fileButton.setAttribute('aria-pressed', 'false');
    fileButton.addEventListener('click', () => this.selectFile(file.path));
    fileButton.append(navStatus);
    this.fileNavigation.append(fileButton);

    fileEditor.deleteCheckbox = deleteCheckbox;
    this.editors.set(file.path, fileEditor);
    resolveButton.addEventListener('click', () => {
      if (hasConflictMarkers(editorSegment.view?.state.doc.toString() ?? textarea.value)) return;
      fileEditor.resolved = true;
      this.updateFileStatus(file.path);
    });
    this.updateFileStatus(file.path);
    if (!this.activeFilePath) this.selectFile(file.path);
  }



  private updateFileStatus(path: string) {
    const editor = this.editors.get(path);
    if (!editor) return;
    const content = editor.segments.map((segment) => segment.view?.state.doc.toString() ?? segment.textarea.value).join('');
    const markerCount = countConflictMarkers(content);
    const deleted = editor.deleteCheckbox.checked;
    if (deleted) {
      editor.resolved = true;
      editor.statusLabel.textContent = 'File will be deleted';
      editor.navStatus.textContent = 'Deleted';
      editor.resolveButton.disabled = true;
    } else if (editor.resolved && markerCount === 0) {
      editor.statusLabel.textContent = 'Resolved';
      editor.navStatus.textContent = '✓';
      editor.resolveButton.disabled = true;
    } else {
      editor.resolved = false;
      editor.statusLabel.textContent = markerCount > 0 ? `${markerCount} unresolved conflict(s)` : 'Ready to mark as resolved';
      editor.navStatus.textContent = markerCount > 0 ? `(${markerCount})` : '○';
      editor.resolveButton.disabled = hasConflictMarkers(content);
    }
    editor.resolveButton.classList.toggle('positive', !editor.resolveButton.disabled && !editor.resolved);
  }

  private selectFile(path: string) {
    if (!this.filePanels || !this.fileNavigation) return;
    this.activeFilePath = path;
    for (const panel of Array.from(this.filePanels.children) as HTMLElement[]) {
      const isActive = panel.getAttribute('aria-label') === `Conflict editor for ${path}`;
      panel.classList.toggle('tw-hidden', !isActive);
    }
    for (const button of Array.from(this.fileNavigation.querySelectorAll('button'))) {
      const isActive = button.textContent === path;
      button.classList.toggle('primary', isActive);
      button.setAttribute('aria-pressed', String(isActive));
    }
  }

  private async submit() {
    if (this.editors.size !== this.files.length) return;
    const unresolvedPath = this.files.find((path) => {
      const editor = this.editors.get(path)!;
      return !editor.resolved && !editor.deleteCheckbox.checked;
    });
    if (unresolvedPath) {
      this.status.textContent = 'Mark every file as resolved (or select it for deletion) before committing.';
      this.selectFile(unresolvedPath);
      return;
    }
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
