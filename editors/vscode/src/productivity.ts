import * as vscode from 'vscode';

type Token = {
  text: string;
  start: number;
  end: number;
  kind: 'identifier' | 'punctuation';
};

type Signature = {
  name: string;
  parameters: string[];
};

const typeNames = new Set([
  'BOOL', 'INT', 'LONG', 'OBJECT', 'QUALITY', 'REAL', 'STRING',
  'TIME', 'TIMESTAMP', 'UINT', 'ULONG', 'WORD',
]);

export class CicodeInlayHintsProvider implements vscode.InlayHintsProvider {
  private readonly changed = new vscode.EventEmitter<void>();
  readonly onDidChangeInlayHints = this.changed.event;

  refresh(): void {
    this.changed.fire();
  }

  provideInlayHints(
    document: vscode.TextDocument,
    _range: vscode.Range,
    token: vscode.CancellationToken,
  ): vscode.ProviderResult<vscode.InlayHint[]> {
    if (!vscode.workspace.getConfiguration('cicode').get<boolean>('inlayHints.enabled', true)) {
      return [];
    }

    const signatures = new Map<string, Signature | null>();
    const variableNames = new Set<string>();
    const documents = new Set(
      vscode.workspace.textDocuments.filter((item) => item.languageId === 'cicode'),
    );
    documents.add(document);
    for (const candidate of documents) {
      if (token.isCancellationRequested) {
        return [];
      }
      for (const signature of parseSignatures(candidate.getText())) {
        const key = signature.name.toUpperCase();
        signatures.set(key, signatures.has(key) ? null : signature);
      }
      for (const name of typedVariableNames(tokenize(candidate.getText()))) {
        variableNames.add(name);
      }
    }

    const source = document.getText();
    const tokens = tokenize(source);
    const declarations = functionDeclarationNames(tokens);
    const hints: vscode.InlayHint[] = [];
    for (let index = 0; index + 1 < tokens.length; index++) {
      const name = tokens[index];
      if (name.kind !== 'identifier' || tokens[index + 1].text !== '(' ||
        declarations.has(index) || variableNames.has(name.text.toUpperCase()) ||
        index > 0 && (tokens[index - 1].text === '.' || tokens[index - 1].text === ':')) {
        continue;
      }
      const signature = signatures.get(name.text.toUpperCase());
      if (!signature) {
        continue;
      }
      const arguments_ = callArguments(tokens, index + 1);
      if (!arguments_ || arguments_.length > signature.parameters.length) {
        continue;
      }
      for (let argumentIndex = 0; argumentIndex < arguments_.length; argumentIndex++) {
        const argument = arguments_[argumentIndex];
        const label = `${signature.parameters[argumentIndex]}:`;
        const hint = new vscode.InlayHint(
          document.positionAt(tokens[argument].start),
          label,
          vscode.InlayHintKind.Parameter,
        );
        hint.paddingRight = true;
        hint.tooltip = `Parameter ${argumentIndex + 1} of ${signature.name}`;
        hints.push(hint);
      }
    }
    return hints;
  }
}

function parseSignatures(source: string): Signature[] {
  const tokens = tokenize(source);
  const signatures: Signature[] = [];
  for (let index = 0; index + 2 < tokens.length; index++) {
    if (tokens[index].text.toUpperCase() !== 'FUNCTION' ||
      tokens[index + 1].kind !== 'identifier' || tokens[index + 2].text !== '(') {
      continue;
    }
    const parsed = parseParameters(tokens, index + 2);
    if (parsed) {
      signatures.push({ name: tokens[index + 1].text, parameters: parsed });
    }
  }
  return signatures;
}

function parseParameters(tokens: Token[], openIndex: number): string[] | undefined {
  const parameters: string[] = [];
  const delimiters: string[] = [];
  let start = openIndex + 1;
  for (let index = openIndex + 1; index < tokens.length; index++) {
    const text = tokens[index].text;
    if (isOpeningDelimiter(text)) {
      delimiters.push(text);
    } else if (isClosingDelimiter(text)) {
      if (delimiters.length === 0) {
        if (text !== ')') {
          return undefined;
        }
        if (index > start) {
          const parameter = typedParameterName(tokens.slice(start, index));
          if (!parameter) {
            return undefined;
          }
          parameters.push(parameter);
        }
        return parameters;
      }
      if (matchingDelimiter(delimiters.pop() ?? '') !== text) {
        return undefined;
      }
    } else if (text === ',' && delimiters.length === 0) {
      const parameter = typedParameterName(tokens.slice(start, index));
      if (!parameter) {
        return undefined;
      }
      parameters.push(parameter);
      start = index + 1;
    }
  }
  return undefined;
}

function typedParameterName(tokens: Token[]): string | undefined {
  let declarationEnd = tokens.length;
  const delimiters: string[] = [];
  for (let index = 0; index < tokens.length; index++) {
    const text = tokens[index].text;
    if (isOpeningDelimiter(text)) {
      delimiters.push(text);
    } else if (isClosingDelimiter(text)) {
      if (matchingDelimiter(delimiters.pop() ?? '') !== text) {
        return undefined;
      }
    } else if ((text === '=' || text === ':=') && delimiters.length === 0) {
      declarationEnd = index;
      break;
    }
  }
  if (delimiters.length !== 0) {
    return undefined;
  }
  const declaration = tokens.slice(0, declarationEnd);
  if (declaration.length < 2 || declaration[0].kind !== 'identifier' ||
    !typeNames.has(declaration[0].text.toUpperCase())) {
    return undefined;
  }
  const name = declaration[declaration.length - 1];
  if (name.kind !== 'identifier' || declaration.slice(1, -1).some((item) =>
    item.text !== '*' && !/^\d+$/.test(item.text))) {
    return undefined;
  }
  return name.text;
}

function callArguments(tokens: Token[], openIndex: number): number[] | undefined {
  const arguments_: number[] = [];
  const delimiters: string[] = [];
  let argumentStart = openIndex + 1;
  let hasContent = false;
  for (let index = openIndex + 1; index < tokens.length; index++) {
    const text = tokens[index].text;
    if (isOpeningDelimiter(text)) {
      delimiters.push(text);
      hasContent = true;
    } else if (isClosingDelimiter(text)) {
      if (delimiters.length === 0) {
        if (text !== ')') {
          return undefined;
        }
        if (!hasContent) {
          return arguments_;
        }
        arguments_.push(argumentStart);
        return arguments_;
      }
      if (matchingDelimiter(delimiters.pop() ?? '') !== text) {
        return undefined;
      }
      hasContent = true;
    } else if (text === ',' && delimiters.length === 0) {
      if (!hasContent) {
        return undefined;
      }
      arguments_.push(argumentStart);
      argumentStart = index + 1;
      hasContent = false;
    } else {
      hasContent = true;
    }
  }
  return undefined;
}

function isOpeningDelimiter(text: string): boolean {
  return text === '(' || text === '[' || text === '{';
}

function isClosingDelimiter(text: string): boolean {
  return text === ')' || text === ']' || text === '}';
}

function matchingDelimiter(opening: string): string {
  switch (opening) {
    case '(':
      return ')';
    case '[':
      return ']';
    case '{':
      return '}';
    default:
      return '';
  }
}

function functionDeclarationNames(tokens: Token[]): Set<number> {
  const declarations = new Set<number>();
  for (let index = 0; index + 2 < tokens.length; index++) {
    if (tokens[index].text.toUpperCase() === 'FUNCTION' &&
      tokens[index + 1].kind === 'identifier' && tokens[index + 2].text === '(') {
      declarations.add(index + 1);
    }
  }
  return declarations;
}

function typedVariableNames(tokens: Token[]): Set<string> {
  const names = new Set<string>();
  for (let index = 0; index + 1 < tokens.length; index++) {
    if (tokens[index].kind !== 'identifier' || !typeNames.has(tokens[index].text.toUpperCase())) {
      continue;
    }
    let nameIndex = index + 1;
    if (tokens[nameIndex]?.text === '*') {
      nameIndex++;
      if (/^\d+$/.test(tokens[nameIndex]?.text ?? '')) {
        nameIndex++;
      }
    }
    if (tokens[nameIndex]?.kind !== 'identifier') {
      continue;
    }
    names.add(tokens[nameIndex].text.toUpperCase());
    let depth = 0;
    for (let next = nameIndex + 1; next < tokens.length; next++) {
      const text = tokens[next].text;
      if (text === '(' || text === '[' || text === '{') {
        depth++;
      } else if (text === ')' || text === ']' || text === '}') {
        if (depth > 0) {
          depth--;
        }
      } else if (text === ';' && depth === 0) {
        break;
      } else if (text === ',' && depth === 0) {
        const nextName = tokens[next + 1];
        if (nextName?.kind === 'identifier') {
          names.add(nextName.text.toUpperCase());
        }
      }
    }
  }
  return names;
}

function tokenize(source: string): Token[] {
  const tokens: Token[] = [];
  for (let index = 0; index < source.length;) {
    const character = source[index];
    if (/\s/.test(character)) {
      index++;
      continue;
    }
    if (character === '!' || character === '/' && source[index + 1] === '/') {
      while (index < source.length && source[index] !== '\r' && source[index] !== '\n') {
        index++;
      }
      continue;
    }
    if (character === '/' && source[index + 1] === '*') {
      index += 2;
      while (index < source.length && !(source[index] === '*' && source[index + 1] === '/')) {
        index++;
      }
      index = Math.min(source.length, index + 2);
      continue;
    }
    if (character === '"') {
      index++;
      while (index < source.length) {
        if (source[index] === '^' && source[index + 1] === '"') {
          index += 2;
        } else if (source[index] === '"' && source[index + 1] === '"') {
          index += 2;
        } else if (source[index] === '"') {
          index++;
          break;
        } else {
          index++;
        }
      }
      continue;
    }
    if (/[\p{L}_]/u.test(character)) {
      const start = index++;
      while (index < source.length && /[\p{L}\p{N}_]/u.test(source[index])) {
        index++;
      }
      tokens.push({ text: source.slice(start, index), start, end: index, kind: 'identifier' });
      continue;
    }
    const start = index;
    const twoCharacterOperator = source.slice(index, index + 2);
    index += [':=', '<=', '>=', '<>', '==', '!='].includes(twoCharacterOperator) ? 2 : 1;
    tokens.push({ text: source.slice(start, index), start, end: index, kind: 'punctuation' });
  }
  return tokens;
}
