// Calls that the type check must refuse. "npm run check" fails when one of
// them becomes legal. Nothing imports this file, so no build holds it.
import type { ApiClient, CallId } from "./client";

export function refusedCalls(client: ApiClient): void {
  // @ts-expect-error no route has this operation ID
  void client.call("noSuchRoute");
  // @ts-expect-error a path is no operation ID
  void client.call("/meta");
  // @ts-expect-error the route needs its path parameter
  void client.call("benchGet");
  // @ts-expect-error the path parameter has another name
  void client.call("benchGet", { params: { name: "a" } });
  // @ts-expect-error the route needs a body
  void client.call("instanceStart");
  // @ts-expect-error the body has a field of another type
  void client.call("instanceStart", { body: { model: 1 } });
  // @ts-expect-error the body has a field that the route does not know
  void client.call("instanceStart", { body: { model: "a", modle: "a" } });
  // @ts-expect-error the route takes no body
  void client.call("benchList", { body: {} });
  // @ts-expect-error the query value has another type
  void client.call("doctor", { query: { fresh: "true" } });
  // @ts-expect-error the route needs the query parameter repo
  void client.call("hubRepo");
  // @ts-expect-error an open route is called without the token
  void client.call("ping");
  // @ts-expect-error a session route is never called without the token
  void client.call("benchList", { auth: false });
  // @ts-expect-error a stream is no call
  void client.call("events");
  // @ts-expect-error a workbench has no admin token
  void client.call("nonce");
}

// The method belongs to the operation ID, so a wrong method is a wrong ID or
// a wrong answer.
export async function refusedAnswer(client: ApiClient): Promise<string> {
  // @ts-expect-error the answer of the route is no text
  return client.call("benchList");
}

/** The actions of a download that take no body. Each one is a route with the same shape. */
const plainActions = {
  pause: "hubDownloadPause",
  resume: "hubDownloadResume",
  retry: "hubDownloadRetry",
} as const;

// A union of routes with the same shape is legal, with the parts they share.
export function acceptedUnion(client: ApiClient, action: keyof typeof plainActions): void {
  void client.call(plainActions[action], { params: { id: "a" } });
}

// A union needs what each member needs: models takes no parameter.
export function refusedUnion(client: ApiClient, flag: boolean): void {
  // @ts-expect-error a union of a route with a parameter and one without needs the parameter
  void client.call(flag ? "modelFacts" : "models");
}

// A variable of the type of every call ID needs the options of every route.
export function refusedVariable(client: ApiClient, id: CallId): void {
  // @ts-expect-error a variable of the type CallId needs options
  void client.call(id);
}

// The stream takes the query that the description names.
export function streamQueries(client: ApiClient): void {
  const signal = new AbortController().signal;
  void client.stream("events", { signal, query: { topics: "vitals" } });
  // @ts-expect-error the events stream has the query topics, not this name
  void client.stream("events", { signal, query: { topic: "vitals" } });
}
