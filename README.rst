secfinder
========

``secfinder`` is a small Go utility that walks all files below the current
working directory, counts words, and prints the most frequent ones.

It tries to behave like a "git-aware" word frequency analyzer:

* It uses Git to honor all ``.gitignore`` files in the current worktree.
* It only processes files that look like text (very simple NUL-byte check).
* It splits identifiers and paths using several heuristics:

  - ``camelCase``   → ``camel`` + ``Case``
  - ``PascalCase``  → ``Pascal`` + ``Case``
  - ``kebab-case``  → ``kebab`` + ``case``
  - ``snake_case``  → ``snake`` + ``case``
  - ``foo/bar``     → ``foo`` + ``bar``
  - ``foo.bar``     → ``foo`` + ``bar``
  - ``foo|bar``     → ``foo`` + ``bar``

* Counting is case-insensitive.
* The output is sorted by frequency (descending), then alphabetically,
  and only the top 1024 words are shown.


How it discovers files
----------------------

When invoked inside a Git worktree, ``secfinder`` runs:

- ``git rev-parse --show-toplevel`` to find the repository root.
- ``git ls-files --cached --others --exclude-standard -z`` to list all
  tracked and untracked (but not ignored) files.

It then filters that list down to files at or below the current working
directory and processes them.

If any of these Git operations fail (for example, if you're not in a Git
repository or ``git`` is not installed), it falls back to a plain
recursive directory walk starting at ``.`` and skips the ``.git`` directory.


Building and running
--------------------

Requirements:

* Go 1.22+ (earlier versions might also work with minor tweaks).

To build a binary:

.. code-block:: bash

   go build -o secfinder .

Then run it from any directory within your Git worktree:

.. code-block:: bash

   ./secfinder

Or you can skip building and run it directly with:

.. code-block:: bash

   go run .

The program prints lines like:

.. code-block:: text

       120 the
        95 func
        80 error
        75 return
        60 nil

Each line is ``COUNT WORD``, with the most frequent words listed first.


Notes and limitations
---------------------

* Binary detection is intentionally simple (it skips files whose first
  1024 bytes contain a NUL byte). This is usually enough to avoid
  images, archives, etc.
* Word splitting is heuristic and geared toward common programming
  identifiers and paths. It may not perfectly handle every edge case,
  but should behave sensibly for typical source trees.
* Only files under the current working directory are analyzed, even if
  the Git repository root is higher up.
