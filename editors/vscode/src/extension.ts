import { existsSync } from 'node:fs';
import * as path from 'node:path';
import * as vscode from 'vscode';
import {
  LanguageClient,
  LanguageClientOptions,
  ServerOptions,
  TransportKind,
} from 'vscode-languageclient/node';
import { CicodeInlayHintsProvider } from './productivity';

let client: LanguageClient | undefined;

type FunctionDocumentation = {
  name: string;
  parameters: string[];
  line: number;
  indent: string;
};

function resolveToolPath(configuredPath: string, extensionPath: string, toolName: string): string {
  if (configuredPath !== toolName) {
    return configuredPath;
  }

  const executableName = process.platform === 'win32' ? `${toolName}.exe` : toolName;
  const repositoryExecutable = path.resolve(extensionPath, '..', '..', executableName);
  return existsSync(repositoryExecutable) ? repositoryExecutable : configuredPath;
}

export async function activate(context: vscode.ExtensionContext): Promise<void> {
  const configuration = vscode.workspace.getConfiguration('cicode');
  const serverPath = resolveToolPath(
    configuration.get<string>('languageServer.path', 'cicode-lsp'),
    context.extensionPath,
    'cicode-lsp',
  );
  const serverArgs = configuration.get<string[]>('languageServer.args', []);
  const serverOptions: ServerOptions = {
    command: serverPath,
    args: serverArgs,
    transport: TransportKind.stdio,
  };
  const clientOptions: LanguageClientOptions = {
    documentSelector: [{ scheme: 'file', language: 'cicode' }],
    initializationOptions: {
      undeclaredNames: configuration.get<boolean>('diagnostics.undeclaredNames', false),
      typeChecking: configuration.get<boolean>('diagnostics.typeChecking', false),
    },
  };

  client = new LanguageClient('cicode', 'Cicode Language Server', serverOptions, clientOptions);
  context.subscriptions.push(client);

  await client.start();
  const inlayHints = new CicodeInlayHintsProvider();
  context.subscriptions.push(
    vscode.languages.registerInlayHintsProvider({ language: 'cicode' }, inlayHints),
    vscode.workspace.onDidChangeTextDocument((event) => {
      if (event.document.languageId === 'cicode') {
        inlayHints.refresh();
      }
    }),
    vscode.workspace.onDidOpenTextDocument((document) => {
      if (document.languageId === 'cicode') {
        inlayHints.refresh();
      }
    }),
    vscode.workspace.onDidCloseTextDocument((document) => {
      if (document.languageId === 'cicode') {
        inlayHints.refresh();
      }
    }),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration('cicode.inlayHints.enabled')) {
        inlayHints.refresh();
      }
      if (event.affectsConfiguration('cicode.diagnostics.undeclaredNames') && client) {
        const undeclaredNames = vscode.workspace
          .getConfiguration('cicode')
          .get<boolean>('diagnostics.undeclaredNames', false);
        const typeChecking = vscode.workspace
          .getConfiguration('cicode')
          .get<boolean>('diagnostics.typeChecking', false);
        void client.sendNotification('workspace/didChangeConfiguration', {
          settings: {
            cicode: {
              diagnostics: { undeclaredNames, typeChecking },
            },
          },
        });
      }
      if (event.affectsConfiguration('cicode.diagnostics.typeChecking') && client) {
        const undeclaredNames = vscode.workspace
          .getConfiguration('cicode')
          .get<boolean>('diagnostics.undeclaredNames', false);
        const typeChecking = vscode.workspace
          .getConfiguration('cicode')
          .get<boolean>('diagnostics.typeChecking', false);
        void client.sendNotification('workspace/didChangeConfiguration', {
          settings: {
            cicode: {
              diagnostics: { undeclaredNames, typeChecking },
            },
          },
        });
      }
    }),
    vscode.commands.registerCommand('cicode.insertDocComment', insertDocComment),
    vscode.commands.registerCommand('cicode.openFunctionHelp', openFunctionHelp),
  );
}

async function insertDocComment(): Promise<void> {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.document.languageId !== 'cicode' || !client) {
    return;
  }
  const position = editor.selection.active;
  const documentation = await client.sendRequest<FunctionDocumentation | null>(
    'workspace/executeCommand',
    {
      command: 'cicode.getFunctionDoc',
      arguments: [{
        uri: editor.document.uri.toString(),
        line: position.line,
        character: position.character,
      }],
    },
  );
  if (!documentation) {
    void vscode.window.showInformationMessage('Place the cursor on a parsed Cicode function declaration.');
    return;
  }
  const config = vscode.workspace.getConfiguration('cicode');
  const template = config.get<string>(
    'documentation.template',
    '/**\n * ${function}\n *\n * ${parameters}\n */',
  );
  const parameterLines = documentation.parameters
    .map((parameter) => ` * @param ${parameter}`)
    .join('\n');
  const rendered = template
    .replaceAll('${function}', documentation.name)
    .replaceAll('${parameters}', parameterLines);
  const eol = editor.document.eol === vscode.EndOfLine.CRLF ? '\r\n' : '\n';
  const insertion = rendered.split(/\r?\n/).map((line) => documentation.indent + line).join(eol) + eol;
  const line = editor.document.lineAt(documentation.line);
  if (documentation.line > 0) {
    const previousText = editor.document.lineAt(documentation.line - 1).text.trim();
    if (previousText.endsWith('*/')) {
      void vscode.window.showInformationMessage('A comment already appears above this function.');
      return;
    }
  }
  const edit = new vscode.WorkspaceEdit();
  edit.insert(editor.document.uri, new vscode.Position(documentation.line, 0), insertion);
  if (!await vscode.workspace.applyEdit(edit)) {
    throw new Error('VS Code could not insert the Cicode documentation comment.');
  }
  await editor.revealRange(line.range, vscode.TextEditorRevealType.InCenterIfOutsideViewport);
}

async function openFunctionHelp(): Promise<void> {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.document.languageId !== 'cicode' || !client) {
    return;
  }
  const selection = editor.selection;
  const range = selection.isEmpty
    ? editor.document.getWordRangeAtPosition(selection.active, /[\p{L}\p{N}_]+/u)
    : selection;
  const name = range ? editor.document.getText(range) : '';
  if (!name) {
    void vscode.window.showInformationMessage('Select a documented Cicode standard function.');
    return;
  }
  const url = await client.sendRequest<string | null>('workspace/executeCommand', {
    command: 'cicode.getFunctionHelp',
    arguments: [name],
  });
  if (!url) {
    void vscode.window.showInformationMessage(`No offline help link is available for ${name}.`);
    return;
  }
  await vscode.env.openExternal(vscode.Uri.parse(url));
}

export async function deactivate(): Promise<void> {
  await client?.stop();
  client = undefined;
}