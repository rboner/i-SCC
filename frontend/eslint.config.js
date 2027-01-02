import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import tseslint from 'typescript-eslint';

// Material UI 9 takes a path into the theme in `sx` only. As a property it is no
// colour to the browser, and the text stays black without a word.
const color = {
  selector: 'JSXAttribute[name.name="color"] Literal[value=/[.]/]',
  message: 'Write color="textSecondary", or the path in sx.',
};
// These three hold the order of the files that the developer asked for in the
// review of #28.
const types = {
  selector: 'TSInterfaceDeclaration, ExportNamedDeclaration > TSTypeAliasDeclaration',
  message: 'A type has its place in src/types.',
};
const component = [
  'FunctionDeclaration[id.name=/^[A-Z]/]',
  'VariableDeclaration[declarations.0.id.name=/^[A-Z][a-z]/]',
  'ExportNamedDeclaration[declaration.id.name=/^[A-Z]/]',
  'ExportNamedDeclaration[declaration.declarations.0.id.name=/^[A-Z][a-z]/]',
].join(', ');
const alone = {
  selector: `Program > :matches(${component}) ~ :matches(${component})`,
  message: 'A component has a file of its own.',
};
const nothingElse = {
  selector:
    'ExportNamedDeclaration > FunctionDeclaration[id.name=/^[a-z]/], ExportNamedDeclaration > VariableDeclaration',
  message: 'The file of a component exports the component and nothing else.',
};

export default tseslint.config(
  { ignores: ['dist', 'node_modules'] },
  js.configs.recommended,
  ...tseslint.configs.strictTypeChecked,
  reactHooks.configs.flat.recommended,
  {
    languageOptions: { parserOptions: { projectService: { allowDefaultProject: ['eslint.config.js'] } } },
    rules: {
      // A number in a sentence is a number in a sentence.
      '@typescript-eslint/restrict-template-expressions': ['error', { allowNumber: true }],
      '@typescript-eslint/no-confusing-void-expression': ['error', { ignoreArrowShorthand: true }],
      'no-restricted-syntax': ['error', color, types],
    },
  },
  { files: ['src/types/**'], rules: { 'no-restricted-syntax': ['error', color] } },
  {
    files: ['**/*.tsx'],
    ignores: ['**/*.test.tsx'],
    rules: { 'no-restricted-syntax': ['error', color, types, alone, nothingElse] },
  },
  { files: ['eslint.config.js'], extends: [tseslint.configs.disableTypeChecked] },
);
