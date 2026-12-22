# D1409: A clear deletes a usage day that was not read

Date: 2026-12-22

## Decision

Adds to D114. A clear of the usage history deletes every day, also one that was not read. A day that another program holds can stay, and the clear then answers an error. A stop writes the last uses of the API keys that wait in memory. It never writes over a file that it could not read, and the waiting uses are then lost.

## Why

A person who clears the history wants no day to stay. A last use is a hint, and it is not worth a stop that fails or waits for long.

## Rejected

- A clear that keeps an unread day: the page would say that the history is empty, and the day would come back.
- A second file for the waiting uses: two files can disagree.
