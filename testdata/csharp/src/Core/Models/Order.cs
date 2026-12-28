using System;
using System.Collections.Generic;
using Newtonsoft.Json.Linq;

namespace Acme.Core.Models
{
    [Marked]
    public partial class Order : Entity<Guid>, IPriced
    {
        public Status Status { get; set; }
        private readonly List<Line> lines = new();
        public Line.Kind Kind => lines[0].Kind;
        public string Text => Formatter.Format(this);
        public T Echo<T>(T item) where T : Money => item;
        event Changed OnChanged;
    }

    public delegate void Changed(object sender);
}
