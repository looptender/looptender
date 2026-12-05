// Retain only finite named test outcomes, no diagnostic objects or ambient data.
export default async function* reporter(events) {
  for await (const {type, data} of events) {
    if (type === 'test:pass' || type === 'test:fail') {
      yield JSON.stringify({type, name:data.name, skip:!!data.skip}) + '\n';
    }
  }
}
