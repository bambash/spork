import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["dist", "coverage", "src/api/types.gen.ts"] },
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
    plugins: { "react-hooks": reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/consistent-type-imports": "error",
      "no-console": ["error", { allow: ["warn", "error"] }],
    },
  },
  {
    // A page names a route by its operation ID (D1603). The client, the tests
    // and the fake daemon of the tests hold paths.
    files: ["src/**/*.{ts,tsx}"],
    ignores: ["src/api/**", "src/test/**", "src/**/*.test.{ts,tsx}"],
    rules: {
      "no-restricted-syntax": [
        "error",
        {
          selector: "CallExpression[callee.property.name=/^(request|openStream|postStream)$/]",
          message: "Call the route by its operation ID: client.call or client.stream.",
        },
        {
          selector: "Literal[value=/^.api.v1(.|$)/]",
          message: "Do not write a path of the control API. Call the route by its operation ID.",
        },
        {
          selector: "TemplateElement[value.raw=/^.api.v1(.|$)/]",
          message: "Do not write a path of the control API. Call the route by its operation ID.",
        },
      ],
    },
  },
);
