# Debug Mode Feature Prompt

**Original request (2026-06-18):**

> Extend the GUI runner with Debug Mode. We should be able to Run or Debug a test session
> or individual test cases. Think about a user-friendly UI to support this feature.
> We want to be able to run a test case step by step, showing each individual step,
> and replace it if the user decides to do so. Replacing means recording mouse/keyboard
> actions. So the user can visually fix a test case by recapturing all steps of it or
> individual steps.

## Scope

- GUI mode switch: **Run** vs **Debug**
- Debug: step-through execution paused before every step, waiting for user to Continue / Skip / Replace
- Replace: record a real interaction (mouse clicks, key presses) and write the captured
  machine commands back into the YAML, replacing the existing step commands
- Individual-step re-record while the rest of the case stays intact
- Full-case re-record option (replace all steps in one pass)
