### Design

File these as `--kind design`. Design is how the change is shaped. Read it for each of these:

- Names. Does each new name say what the thing is, and match what the code around it calls the same idea?
- Where behavior lives. Is the logic on the type or in the package that owns the data, or has it leaked into a caller, a helper or a new layer that only passes things along?
- Interfaces. Does each new function, type or module hide a decision behind a small interface, or does it add methods and parameters the caller has to understand to use it?
- The model. Do the new types and fields match how the domain is spoken about, and does the change fit the patterns this codebase already uses for the same job?
- Duplication and special cases. Is this a second copy of something that exists, or a flag or branch a simpler shape would not need?

Say what you would do instead and what it buys. A design concern needs the same evidence as a bug: point at the existing name, pattern or owner it departs from. It is `medium` or `high` only when it would be costly to change after merging, such as a public name, a stored format or a boundary other code will build on. A name that could be a little better is `low`.
