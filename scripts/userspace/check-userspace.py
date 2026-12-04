#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Compare API, CLI, configuration and migration snapshots.

Snapshot: schema=olivares.userspace/1; openapi/openapi_beta are complete documents;
cli is the TestCLIRefDump object; config/environment map names to default values;
paths lists installed files, service names and package names; migrations records
compiled versions and SQL hashes; runtime records literal CLI exits and JSON. No credentials.
Candidate classifications pin one finding, its exact values, reason and evidence.
An edition removal is reported apart: an operation the Community documents leave out because
the candidate tree places it above Community (core/api/edition_routes.go: the route gate's
tables, communityUndescribed included; core/modulespec/modules.json: a module's edition), and a CLI verb under a namespace that
modules.json places above Community and the candidate tree's Community table withholds
(modules/registry/constructors.gen.go). Every other removal stays a finding.
Exit 0: compared contracts compatible; 1: differences; 2: invalid snapshot.
With --openapi-only the snapshots hold only openapi, openapi_beta and, for the published one,
open_json_operations (the candidate also its classifications); see openapi_light.py.
"""
import argparse
import json
import re
import sys
from pathlib import Path

METHODS = {'get', 'post', 'put', 'patch', 'delete', 'head', 'options'}
BOUND_MET = {'minimum': lambda v, b: v >= b, 'exclusiveMinimum': lambda v, b: v > b,
             'maximum': lambda v, b: v <= b, 'exclusiveMaximum': lambda v, b: v < b,
             'minLength': lambda v, b: len(v) >= b, 'maxLength': lambda v, b: len(v) <= b}


def enum_meets(old, key, bound):
    """A published input enum admitted only its values: a new bound they all meet refuses none."""
    met, values = BOUND_MET.get(key), old.get('enum')
    if met is None or not isinstance(values, list) or not values:
        return False
    try:
        return all(not isinstance(value, bool) and met(value, bound) for value in values)
    except TypeError:
        return False


def resolve(schema, doc):
    seen = set()
    while isinstance(schema, dict) and '$ref' in schema:
        ref = schema['$ref']
        if not ref.startswith('#/') or ref in seen:
            raise ValueError('unresolved or cyclic schema reference: ' + ref)
        seen.add(ref)
        schema = doc
        for part in ref[2:].split('/'):
            schema = schema[part.replace('~1', '/').replace('~0', '~')]
    return schema


# Where both a union branch and the keywords beside it bound a number, the stricter bound applies.
STRICTER = {'minimum': max, 'exclusiveMinimum': max, 'minLength': max, 'minItems': max, 'minProperties': max,
            'maximum': min, 'exclusiveMaximum': min, 'maxLength': min, 'maxItems': min, 'maxProperties': min}
MERGED, CANONICAL = {}, {}


def number(value):
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def inline(schema):
    return isinstance(schema, dict) and '$ref' not in schema


def fields(schema):
    properties = schema.get('properties')
    return properties if isinstance(properties, dict) else {}


def conjoin(first, second):
    """One schema both apply: shared numeric bounds take the stricter value, required and
    properties unite (an inline property both describe is conjoined the same way) and enums
    intersect; anything else they set differently stays under allOf, which the check reviews.
    References are not followed, so the walk ends with the JSON it reads."""
    out, contradicted = dict(first), False
    for name, value in second.items():
        if name not in out or out[name] == value:
            out[name] = value
        elif name == 'required':
            out[name] = sorted(set(out[name] or []) | set(value or []))
        elif name == 'properties' and isinstance(out[name], dict) and isinstance(value, dict):
            properties = dict(out[name])
            for field, schema in value.items():
                mine = properties.setdefault(field, schema)
                if mine != schema:
                    if inline(mine) and inline(schema):
                        properties[field] = conjoin(mine, schema)
                    else:
                        contradicted = True
            out[name] = properties
        elif name in STRICTER and number(out[name]) and number(value):
            out[name] = STRICTER[name](out[name], value)
        elif name == 'enum' and isinstance(out[name], list) and isinstance(value, list):
            out[name] = [item for item in out[name] if item in value]
        else:
            contradicted = True
    # A closed side (additionalProperties other than true or absent) refuses a field only the other defines.
    for closed, other in ((first, second), (second, first)):
        if (closed.get('additionalProperties', True) is not True
                and set(fields(other)) - set(fields(closed))):
            contradicted = True
    if contradicted:
        out['allOf'] = [*out.get('allOf', []), second]
    return out


def with_siblings(schema, keyword, index, doc):
    """A union branch applies together with the keywords beside the union."""
    key = (id(schema), keyword, index)
    if key in MERGED and MERGED[key][0] is schema:
        return MERGED[key][1]
    branch = schema[keyword][index]
    resolved = resolve(branch, doc)
    beside = {name: value for name, value in schema.items() if name != keyword}
    merged = branch
    if beside and isinstance(resolved, dict):
        merged = conjoin(beside, resolved)
        # One object per content keeps schema_diff's identity-based cycle stop working
        # when a branch refers back to its own union.
        merged = CANONICAL.setdefault((id(doc), json.dumps(merged, sort_keys=True)), merged)
    MERGED[key] = (schema, merged)
    return merged


def schema_diff(old, new, odoc, ndoc, path, input_schema, seen=(), open_enums=False, warnings=None):
    old, new = resolve(old, odoc), resolve(new, ndoc)
    pair = (id(old), id(new), input_schema)
    if pair in seen:
        return []
    seen += (pair,)
    # A retained union branch preserves the old contract, even when nested.
    for keyword in ('oneOf', 'anyOf'):
        if keyword in old:
            return [finding for index in range(len(old[keyword]))
                    for finding in schema_diff(with_siblings(old, keyword, index, odoc), new, odoc, ndoc, path,
                                               input_schema, seen, open_enums, warnings)]
        if keyword in new:
            choices = [schema_diff(old, with_siblings(new, keyword, index, ndoc), odoc, ndoc, path, input_schema,
                                   seen, open_enums, warnings)
                       for index in range(len(new[keyword]))]
            return min(choices, key=len) if choices else [path + ': empty union']
    findings = []
    for key in ('type', 'default'):
        if old.get(key) != new.get(key):
            findings.append(path + ': changed ' + key)
    if input_schema:
        for key in ('minimum', 'exclusiveMinimum', 'minLength', 'minItems', 'minProperties'):
            if key in new and (key not in old or new[key] > old[key]) and not enum_meets(old, key, new[key]):
                findings.append(path + ': tightened ' + key)
        for key in ('maximum', 'exclusiveMaximum', 'maxLength', 'maxItems', 'maxProperties'):
            if key in new and (key not in old or new[key] < old[key]) and not enum_meets(old, key, new[key]):
                findings.append(path + ': tightened ' + key)
        if new.get('pattern') != old.get('pattern') and new.get('pattern') is not None:
            findings.append(path + ': changed input pattern')
        if set(new.get('required') or []) - set(old.get('required') or []):
            findings.append(path + ': new required inputs')
        if new.get('additionalProperties') is False and old.get('additionalProperties') is not False:
            findings.append(path + ': additional inputs refused')
        if 'enum' in new and ('enum' not in old or not set(old['enum']) <= set(new['enum'])):
            findings.append(path + ': input enum narrowed')
    elif set(old.get('required') or []) - set(new.get('required') or []):
        findings.append(path + ': required output fields weakened')
    if not input_schema and 'enum' in old:
        if 'enum' not in new or not set(old['enum']) <= set(new['enum']):
            findings.append(path + ': output enum values removed')
        if set(new.get('enum', [])) - set(old['enum']):
            message = path + ': output enum expanded'
            if open_enums and warnings is not None:
                warnings.append(message + '; published SDKs decode generic JSON')
            else:
                findings.append(message)
    for name, field in old.get('properties', {}).items():
        after = new.get('properties', {}).get(name)
        if after is None:
            findings.append(path + '.' + name + ': field removed')
        else:
            findings += schema_diff(field, after, odoc, ndoc, path + '.' + name, input_schema, seen, open_enums, warnings)
    if 'items' in old:
        findings += schema_diff(old['items'], new.get('items', {}), odoc, ndoc, path + '[]', input_schema, seen, open_enums, warnings)
    for keyword in ('allOf', 'not', 'if', 'then', 'else', 'const'):
        if old.get(keyword) != new.get(keyword):
            findings.append(path + ': review changed ' + keyword)
    return findings


def api_diff(old, new, open_operations=(), warnings=None):
    findings = []
    for path, item in old['paths'].items():
        item = resolve(item, old)
        newitem = resolve(new['paths'].get(path, {}), new)
        for method in METHODS & item.keys():
            label = method.upper() + ' ' + path
            after = newitem.get(method)
            if after is None:
                findings.append(label + ': operation removed')
                continue
            before = item[method]
            if warnings is not None and after.get('deprecated') and not before.get('deprecated'):
                warnings.append(label + ': deprecated')
            parameters = {}
            added = {}
            for source, document, output in (([item, before], old, parameters), ([newitem, after], new, added)):
                for owner in source:
                    for entry in owner.get('parameters', []):
                        parameter = resolve(entry, document)
                        output[(parameter['in'], parameter['name'])] = parameter
            for key, parameter in parameters.items():
                if key not in added:
                    findings.append(label + ': parameter removed ' + repr(key))
                else:
                    findings += schema_diff(parameter.get('schema', {}), added[key].get('schema', {}), old, new, label + ' ' + repr(key), True)
            for key, parameter in added.items():
                if parameter.get('required') and not parameters.get(key, {}).get('required'):
                    findings.append(label + ': new required parameter ' + repr(key))
            bbody, abody = resolve(before.get('requestBody', {}), old), resolve(after.get('requestBody', {}), new)
            if abody.get('required') and not bbody.get('required'):
                findings.append(label + ': request body now required')
            for media, content in bbody.get('content', {}).items():
                other = abody.get('content', {}).get(media)
                if other is None:
                    findings.append(label + ': request media removed ' + media)
                else:
                    findings += schema_diff(content.get('schema', {}), other.get('schema', {}), old, new, label + ' request', True)
            for status, response in before.get('responses', {}).items():
                if status not in after.get('responses', {}):
                    findings.append(label + ': status removed ' + status)
                    continue
                response = resolve(response, old)
                other = resolve(after['responses'][status], new)
                for media, content in response.get('content', {}).items():
                    ac = other.get('content', {}).get(media)
                    if ac is None:
                        findings.append(label + ': response media removed ' + media)
                    else:
                        findings += schema_diff(content.get('schema', {}), ac.get('schema', {}), old, new,
                                                label + ' response ' + status, False,
                                                open_enums=label in open_operations, warnings=warnings)
    return findings


def json_diff(old, new, path):
    findings = []
    if type(old) is not type(new):
        return [path + ': JSON type changed']
    if isinstance(old, dict):
        for key, value in old.items():
            if key not in new:
                findings.append(path + '.' + key + ': JSON key removed')
            else:
                findings += json_diff(value, new[key], path + '.' + key)
    elif isinstance(old, list) and old:
        if not new:
            findings.append(path + ': JSON array lost its old rows')
        else:
            for row in old:
                choices = [json_diff(row, other, path + '[]') for other in new]
                findings += min(choices, key=len)
    return findings


def beta_with_promoted(old_beta, new_beta, new_stable):
    """The candidate's beta document, plus the operations it gave to the stable one.

    A module operation that moved from the beta document to the stable one is promoted, not removed:
    its path, method and shapes are still served, under a stronger promise. The view holds each
    operation the published beta document had that the candidate's beta document no longer has and
    the candidate's stable document has, taken from the stable one, so it is compared as it is
    published now. An operation in neither stays a removal.
    """
    paths = dict(new_beta['paths'])
    for path, item in old_beta['paths'].items():
        stable_item = resolve(new_stable['paths'].get(path, {}), new_stable)
        kept = dict(resolve(paths.get(path, {}), new_beta))
        moved = False
        for method in METHODS & resolve(item, old_beta).keys():
            if method not in kept and method in stable_item:
                kept[method] = stable_item[method]
                moved = True
        if moved:
            paths[path] = kept
    view = dict(new_beta)
    view['paths'] = paths
    # A moved operation may name a component the beta document does not carry; the stable one does.
    components = dict(new_stable.get('components', {}))
    components.update(new_beta.get('components', {}))
    components['schemas'] = {**new_stable.get('components', {}).get('schemas', {}),
                             **new_beta.get('components', {}).get('schemas', {})}
    view['components'] = components
    return view


def compare_openapi(old, new, warnings=None):
    findings = []
    for key in ('openapi', 'openapi_beta'):
        notices = []
        candidate = new[key]
        if key == 'openapi_beta':
            candidate = beta_with_promoted(old[key], new[key], new['openapi'])
        findings += [key + ': ' + finding for finding in api_diff(old[key], candidate,
                                                                 old.get('open_json_operations', []), notices)]
        if warnings is not None:
            warnings.extend(key + ': ' + notice for notice in notices)
    return findings


def compare(old, new, warnings=None):
    findings = compare_openapi(old, new, warnings)
    before = {c['path']: c for c in old['cli']['commands']}
    after = {c['path']: c for c in new['cli']['commands']}
    for path, command in before.items():
        if path not in after:
            findings.append(path + ': command removed')
            continue
        if warnings is not None and after[path].get('deprecated') and after[path]['deprecated'] != command.get('deprecated'):
            warnings.append(path + ': ' + after[path]['deprecated'])
        if command.get('runnable') and not after[path].get('runnable'):
            findings.append(path + ': no longer runnable')
        for alias in set(command.get('aliases', [])) - set(after[path].get('aliases', [])):
            findings.append(path + ': alias removed ' + alias)
        flags = {flag['name']: flag for flag in command.get('flags', [])}
        newflags = {flag['name']: flag for flag in after[path].get('flags', [])}
        for name, flag in flags.items():
            if name not in newflags:
                findings.append(path + ': flag removed ' + name)
            else:
                if warnings is not None and newflags[name].get('deprecated') and newflags[name]['deprecated'] != flag.get('deprecated'):
                    warnings.append(path + ' --' + name + ': ' + newflags[name]['deprecated'])
                for key in ('type', 'default', 'shorthand'):
                    if flag.get(key) != newflags[name].get(key):
                        if key == 'default' and 'effective_default' in flag and flag['effective_default'] == newflags[name].get('effective_default'):
                            if warnings is not None:
                                warnings.append(path + ': flag ' + name + ' metadata default changed; native effective default preserved')
                            continue
                        findings.append(path + ': flag ' + name + ' changed ' + key)
                if 'effective_default' in flag and flag['effective_default'] != newflags[name].get('effective_default'):
                    findings.append(path + ': flag ' + name + ' effective default changed')
        for name, flag in newflags.items():
            if flag.get('required') and not flags.get(name, {}).get('required'):
                findings.append(path + ': flag now required ' + name)
    for key in ('config', 'environment'):
        for name, default in old[key].items():
            if name not in new[key]:
                findings.append(key + ': key removed ' + name)
            elif new[key][name] != default:
                findings.append(key + ': changed default ' + name)
    findings += ['path removed: ' + path for path in set(old['paths']) - set(new['paths'])]
    for engine, history in old['migrations'].items():
        other = new['migrations'].get(engine, {})
        versions = history['versions']
        if other.get('versions', [])[:len(versions)] != versions:
            findings.append(engine + ': migration versions are not a forward-only prefix')
        for path, digest in history['files'].items():
            if other.get('files', {}).get(path) != digest:
                findings.append(engine + ': published migration removed or rewritten: ' + path)
    for name, result in old['runtime'].items():
        other = new['runtime'].get(name)
        if other is None:
            findings.append(name + ': literal CLI case removed')
            continue
        if result['exit'] != other['exit']:
            findings.append(name + ': CLI exit changed')
        if 'json' in result:
            if 'json' not in other:
                findings.append(name + ': CLI JSON unavailable')
            else:
                findings += json_diff(result['json'], other['json'], name)
        if 'text' in result and result['text'] != other.get('text'):
            findings.append(name + ': deterministic CLI text changed')
    return sorted(set(findings))


def load(path):
    value = json.loads(path.read_text())
    if value.get('schema') != 'olivares.userspace/1':
        raise ValueError('unsupported snapshot schema')
    for key in ('openapi', 'openapi_beta'):
        if not isinstance(value[key]['paths'], dict) or not value[key]['paths']:
            raise ValueError('missing API operations')
    if value['cli'].get('schema') != 'olivares.cli-ref/1' or not value['cli']['commands']:
        raise ValueError('missing CLI commands')
    for key in ('config', 'environment'):
        if not isinstance(value[key], dict) or not value[key]:
            raise ValueError('missing ' + key + ' inventory')
    if not isinstance(value['paths'], list) or not value['paths']:
        raise ValueError('missing installed path inventory')
    if set(value['migrations']) != {'sqlite', 'postgres'}:
        raise ValueError('both migration engines are required')
    for history in value['migrations'].values():
        versions = history['versions']
        if not versions or any(type(v) is not int or v <= 0 for v in versions):
            raise ValueError('invalid migration versions')
        if versions != sorted(set(versions)) or not isinstance(history['files'], dict) or not history['files']:
            raise ValueError('invalid migration inventory')
    if not isinstance(value['runtime'], dict) or not value['runtime']:
        raise ValueError('missing literal CLI cases')
    for result in value['runtime'].values():
        if type(result['exit']) is not int:
            raise ValueError('invalid CLI exit')
    return value


def value_at(snapshot, path):
    try:
        for key in path:
            if isinstance(key, dict):
                matches = [item for item in snapshot if all(item.get(k) == v for k, v in key.items())]
                if len(matches) != 1:
                    return None
                snapshot = matches[0]
            else:
                snapshot = snapshot[key]
        return snapshot
    except (KeyError, TypeError, AttributeError):
        return None


def classify(old, new, findings, warnings):
    classified, seen = [], set()
    for row in new.get('classifications', []):
        if (set(row) != {'finding', 'path', 'published', 'candidate', 'reason', 'evidence'}
                or any(not isinstance(row[key], str) or not row[key].strip()
                       for key in ('finding', 'reason', 'evidence'))
                or not isinstance(row['path'], list) or not row['path']
                or any(not isinstance(key, (str, dict)) or not key for key in row['path'])
                or row['published'] is None or row['candidate'] is None
                or row['finding'] in seen):
            raise ValueError('invalid or duplicate classification')
        seen.add(row['finding'])
        if (row['finding'] in findings + warnings
                and value_at(old, row['path']) == row['published']
                and value_at(new, row['path']) == row['candidate']):
            classified.append(row)
    accepted = {row['finding'] for row in classified}
    return ([finding for finding in findings if finding not in accepted],
            [warning for warning in warnings if warning not in accepted], classified)


OPERATION_REMOVAL = re.compile(r'openapi(?:_beta)?: ([A-Z]+) (/\S+): operation removed')
COMMAND_REMOVAL = re.compile(r'olivares ([a-z0-9-]+)(?: [^:]+)?: command removed')
EDITION = r'license\.Edition(Community|Engineer|Business|Enterprise)'


def route_table(source, name, declaration, row):
    """The rows of one table of core/api/edition_routes.go; an unreadable one is ValueError."""
    block = re.search(declaration, source, re.S)
    if not block:
        raise ValueError('core/api/edition_routes.go declares no readable ' + name)
    rows = []
    for line in block[1].splitlines():
        if line.strip() and not line.lstrip().startswith('//'):
            match = re.fullmatch(row, line)
            if not match:
                raise ValueError('unrecognized ' + name + ' row: ' + line)
            rows.append(match.groups())
    return rows


def community_describes(root, rows):
    """method, path -> whether the Community documents describe the operation, the way
    core/api CommunityPublishes reads the same tables. A tree without the route gate's
    table places only by module, which classifies fewer removals, never more."""
    modules = {row['namespace']: row['edition'] for row in rows}
    path = root / 'core/api/edition_routes.go'
    open_rows, undescribed, placed, exact = [], [], [], None
    if path.exists():
        source = path.read_text()
        open_rows = route_table(source, 'openRoutes', r'var openRoutes\s*=\s*\[\]struct\s*\{[^}]*\}\s*\{(.*?)\n\}',
                                r'\s*\{"([^"]+)",\s*"([^"]*)"\},?\s*(?://.*)?')
        undescribed = route_table(source, 'communityUndescribed',
                                  r'var communityUndescribed\s*=\s*\[\]struct\s*\{[^}]*\}\s*\{(.*?)\n\}',
                                  r'\s*\{"([^"]+)",\s*"([^"]*)"\},?\s*(?://.*)?')
        placed = route_table(source, 'placedRoutes', r'var placedRoutes\s*=.*?\}\s*\{(.*?)\n\}',
                             r'\s*\{"([^"]+)",\s*"([^"]*)",\s*' + EDITION + r',\s*"[^"]*",\s*"[^"]*"\},?\s*(?://.*)?')
        exact = re.search(r'var sharedProviderCreate\s*=\s*struct\s*\{[^}]*\}\{http\.Method([A-Za-z]+),\s*"([^"]+)",\s*' + EDITION + ',', source)
        if not exact:
            raise ValueError('core/api/edition_routes.go declares no readable sharedProviderCreate')

    def covers(prefix, methods, method, route):
        prefix = prefix.rstrip('/')
        return (route == prefix or route.startswith(prefix + '/')) and method in methods.split()

    def describes(method, route):
        if any(covers(prefix, methods, method, route) for prefix, methods in undescribed):
            return False
        if any(covers(prefix, methods, method, route) for prefix, methods in open_rows):
            return True
        if exact and method == exact[1].upper() and route == exact[2]:
            return exact[3] == 'Community'
        for prefix, methods, edition in placed:
            if covers(prefix, methods, method, route):
                return edition == 'Community'
        if route.startswith('/v1/m/'):
            return modules.get(route.split('/')[3], 'community') == 'community'
        return True
    return describes


def edition_removals(findings, root):
    """Split off the operations and CLI verbs the Community build withholds by edition."""
    operations = {finding: match.groups() for finding in findings if (match := OPERATION_REMOVAL.fullmatch(finding))}
    commands = {finding: match[1] for finding in findings if (match := COMMAND_REMOVAL.fullmatch(finding))}
    if not operations and not commands:
        return findings, []
    rows = json.loads((root / 'core/modulespec/modules.json').read_text())
    removals = []
    if operations:
        describes = community_describes(root, rows)
        removals += [finding for finding, (method, route) in operations.items() if not describes(method, route)]
    if commands:
        listed = re.search(r'^var withheldNamespaces = \[\]string\{(.*)\}$',
                           (root / 'modules/registry/constructors.gen.go').read_text(), re.M)
        if not listed:
            raise ValueError('the Community module table lists no withheld namespaces')
        withheld = set(json.loads('[' + listed[1] + ']'))
        placed = {row['namespace'] for row in rows if row['edition'] != 'community' and row.get('title')}
        removals += [finding for finding, namespace in commands.items() if namespace in withheld & placed]
    removals = sorted(removals)
    return [finding for finding in findings if finding not in removals], removals


def load_openapi(path):
    """The document half of a snapshot: both OpenAPI documents, and what openapi_light.py reads besides."""
    value = json.loads(path.read_text())
    if value.get('schema') != 'olivares.userspace.openapi/1':
        raise ValueError('unsupported snapshot schema')
    for key in ('openapi', 'openapi_beta'):
        if not isinstance(value[key]['paths'], dict) or not value[key]['paths']:
            raise ValueError('missing API operations')
    return value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--openapi-only', action='store_true',
                        help='compare only the two OpenAPI documents (snapshots of schema olivares.userspace.openapi/1)')
    parser.add_argument('published', type=Path)
    parser.add_argument('candidate', type=Path)
    parser.add_argument('--source-root', type=Path, default=Path(__file__).resolve().parents[2],
                        help='the candidate tree (modules.json and the Community module table)')
    args = parser.parse_args()
    try:
        warnings = []
        if args.openapi_only:
            old, new = load_openapi(args.published), load_openapi(args.candidate)
            findings = sorted(set(compare_openapi(old, new, warnings)))
        else:
            old, new = load(args.published), load(args.candidate)
            findings = compare(old, new, warnings)
        findings, warnings, classified = classify(old, new, findings, warnings)
        findings, removals = edition_removals(findings, args.source_root)
        print(json.dumps({'findings': findings, 'warnings': sorted(set(warnings)),
                          'classified': classified, 'edition_removals': removals}, indent=2))
        return 1 if findings else 0
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        print('userspace comparison unavailable: ' + str(error), file=sys.stderr)
        return 2


if __name__ == '__main__':
    sys.exit(main())
