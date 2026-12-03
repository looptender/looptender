// The optional demo validates with the trusted core checkout the caller supplies.
// Core's generated schema API replaced its earlier parse/shape API. Refuse an
// unknown or incomplete contract instead of silently dropping any validation.
export function schemaChecks(schema) {
  if (typeof schema.validate === 'function' && typeof schema.dataSchema === 'function' &&
      typeof schema.problems === 'function' &&
      ['batch', 'batch-response', 'event-data'].every(name => schema.SCHEMAS?.[name]) &&
      schema.SCHEMAS['event-data'].properties?.['session.started']) {
    const check = (name, value) => {
      const errors = schema.validate(name, value);
      if (!Array.isArray(errors) || errors.length) throw new Error(`Sessionpipe ${name} schema validation failed`);
      return value;
    };
    return {
      api: 'generated',
      batch: value => check('batch', value),
      ack: value => check('batch-response', value),
      data: event => {
        const definition = schema.dataSchema(event.type);
        if (definition === undefined) return; // Unknown dotted extensions are permitted.
        const errors = schema.problems(definition, event.data);
        if (!Array.isArray(errors) || errors.length) throw new Error('Sessionpipe event data schema validation failed');
      },
    };
  }
  if (typeof schema.Batch?.parse === 'function' && typeof schema.BatchResponse?.parse === 'function' &&
      typeof schema.EventData?.shape?.['session.started']?.parse === 'function') {
    return {
      api: 'legacy',
      batch: value => schema.Batch.parse(value),
      ack: value => schema.BatchResponse.parse(value),
      data: event => {
        const definition = Object.hasOwn(schema.EventData.shape, event.type) ? schema.EventData.shape[event.type] : undefined;
        if (definition === undefined) return;
        if (typeof definition.parse !== 'function') throw new Error('Unsupported Sessionpipe event data schema export');
        definition.parse(event.data);
      },
    };
  }
  throw new Error('Unsupported Sessionpipe core schema exports: expected generated validate/dataSchema/problems and schemas, or legacy Batch/BatchResponse/EventData parse exports');
}
