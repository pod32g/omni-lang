import * as vscode from 'vscode';
import {
  LanguageClient,
  LanguageClientOptions,
  ServerOptions,
  TransportKind,
} from 'vscode-languageclient/node';
import * as path from 'path';
import * as fs from 'fs';

let client: LanguageClient | null = null;

export function activateLanguageClient(context: vscode.ExtensionContext): LanguageClient {
  // Prefer the Go language server (omnils), which uses the compiler's own
  // frontend; fall back to the bundled TypeScript server if it is not found.
  const omnils = findOmnils();
  let serverOptions: ServerOptions;
  if (omnils) {
    serverOptions = {
      run: { command: omnils, transport: TransportKind.stdio },
      debug: { command: omnils, transport: TransportKind.stdio },
    };
  } else {
    // The bundled server is implemented in Node
    const serverModule = context.asAbsolutePath(path.join('dist', 'server', 'index.js'));

    // The debug options for the server
    const debugOptions = { execArgv: ['--nolazy', '--inspect=6009'] };

    // If the extension is launched in debug mode then the debug server options are used
    // Otherwise the run options are used
    serverOptions = {
      run: { module: serverModule, transport: TransportKind.stdio },
      debug: {
        module: serverModule,
        transport: TransportKind.stdio,
        options: debugOptions,
      },
    };
  }

  // Options to control the language client
  const clientOptions: LanguageClientOptions = {
    // Register the server for OmniLang documents
    documentSelector: [{ scheme: 'file', language: 'omni' }],
    synchronize: {
      // Notify the server about file changes to .omni files contained in the workspace
      fileEvents: vscode.workspace.createFileSystemWatcher('**/*.omni'),
    },
    // Pass workspace folder information
    workspaceFolder: vscode.workspace.workspaceFolders?.[0],
    // Pass initialization options
    initializationOptions: {
      workspaceRoot: vscode.workspace.workspaceFolders?.[0]?.uri.fsPath,
    },
  };

  // Create the language client and start the client
  client = new LanguageClient(
    'omniLang',
    'OmniLang Language Server',
    serverOptions,
    clientOptions
  );

  // Start the client. This will also launch the server
  client.start();

  return client;
}

// findOmnils resolves the `omni.languageServer.path` setting (default
// "omnils"): an absolute or relative path, or a command name looked up on
// PATH. Returns undefined when no executable is found.
function findOmnils(): string | undefined {
  const configured = vscode.workspace
    .getConfiguration('omni')
    .get<string>('languageServer.path', 'omnils')
    .trim();
  if (!configured) {
    return undefined;
  }
  const isFile = (p: string): boolean => {
    try {
      return fs.statSync(p).isFile();
    } catch {
      return false;
    }
  };
  const exts = process.platform === 'win32' ? ['', '.exe'] : [''];
  if (configured.includes('/') || configured.includes('\\')) {
    const base = path.isAbsolute(configured)
      ? configured
      : path.resolve(vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? '', configured);
    return exts.map((e) => base + e).find(isFile);
  }
  for (const dir of (process.env.PATH ?? '').split(path.delimiter)) {
    if (!dir) {
      continue;
    }
    const found = exts.map((e) => path.join(dir, configured + e)).find(isFile);
    if (found) {
      return found;
    }
  }
  return undefined;
}

export function deactivateLanguageClient(): Thenable<void> | undefined {
  if (!client) {
    return undefined;
  }
  return client.stop();
}

